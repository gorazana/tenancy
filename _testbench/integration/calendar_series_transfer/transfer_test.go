package calendar_series_transfer_test

import (
	fixture "app/tests/packages/tenancy/feature/fixture"
	"context"
	"database/sql"
	"fmt"
	"github.com/goravel/framework/contracts/config"
	dbcontracts "github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/module/manifest"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/providers"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type transferORM struct {
	orm.Orm
	pool        *sql.DB
	cfg         dbcontracts.Config
	connections map[string]*transferORM
}

func (o *transferORM) Config() dbcontracts.Config     { return o.cfg }
func (o *transferORM) DB() (*sql.DB, error)           { return o.pool, nil }
func (o *transferORM) Connection(name string) orm.Orm { return o.connections[name] }
func (o *transferORM) Query() orm.Query               { return &transferQuery{} }

type transferQuery struct{ orm.Query }

func (*transferQuery) Driver() string { return "SQLite" }

type transferSchema struct {
	schema.Schema
	o *transferORM
}

func (s *transferSchema) Orm() orm.Orm { return s.o }
func (s *transferSchema) Connection(name string) schema.Schema {
	return &transferSchema{o: s.o.connections[name]}
}

func (s *transferSchema) GetColumns(name string) ([]driver.Column, error) {
	rows, err := s.o.pool.Query("SELECT name FROM pragma_table_info(?) ORDER BY cid", name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []driver.Column
	for rows.Next() {
		var col driver.Column
		if err := rows.Scan(&col.Name); err != nil {
			return nil, err
		}
		result = append(result, col)
	}
	return result, rows.Err()
}
func (s *transferSchema) GetIndexes(name string) ([]driver.Index, error) {
	rows, err := s.o.pool.Query("SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		keys = append(keys, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}
	return []driver.Index{{Primary: true, Unique: true, Columns: keys}}, nil
}

type transferConfig struct {
	config.Config
	values map[string]any
}

func (c *transferConfig) Get(k string, d ...any) any {
	if v, ok := c.values[k]; ok {
		return v
	}
	if len(d) > 0 {
		return d[0]
	}
	return nil
}
func (c *transferConfig) GetString(k string, d ...string) string {
	if v, ok := c.values[k].(string); ok {
		return v
	}
	if len(d) > 0 {
		return d[0]
	}
	return ""
}
func (c *transferConfig) GetInt(k string, d ...int) int {
	if v, ok := c.values[k].(int); ok {
		return v
	}
	if len(d) > 0 {
		return d[0]
	}
	return 0
}

// Actual production transfer copy/digest path, using the Calendar transfer
// definition. No family row is present: the durable marker alone must survive.
func TestCalendarEnrollmentMarkerSurvivesVerifiedTenantCopy(t *testing.T) {
	config := facades.Config()
	config.Add("app.env", "testing")
	config.Add("database.default", "sqlite")
	config.Add("database.connections.sqlite.database", filepath.Join(t.TempDir(), "bootstrap.sqlite"))
	app := fixture.Boot(t)
	if !featuretest.ModuleInstalled(app, "calendar") {
		t.Skip("Calendar is required for the enrollment marker integration")
	}
	registry, err := module.Of(app)
	if err != nil {
		t.Fatal(err)
	}
	calendar, ok := registry.Module("calendar")
	if !ok || !slices.Contains(calendar.Manifest().Storage.Scoped, "calendar_events") {
		t.Fatal("missing event table ownership")
	}
	if err := app.MakeArtisan().Call("migrate"); err != nil {
		t.Fatal(err)
	}
	actual, err := facades.Resolve[*storage.Manager](providers.ManagerBinding)
	if err != nil {
		t.Fatal(err)
	}
	if err := actual.Prepare(t.Context(), actual.SharedConnection()); err != nil {
		t.Fatal(err)
	}
	tables, err := actual.SnapshotSchemas(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var table tenancycontracts.TenantTableDefinition
	for _, candidate := range tables {
		if candidate.Name == "calendar_events" {
			table = candidate
			break
		}
	}
	if table.Name == "" {
		t.Fatal("missing live event metadata")
	}
	cs := map[string]*transferORM{}
	for _, name := range []string{"shared", "isolated"} {
		file := filepath.Join(t.TempDir(), name+".sqlite")
		pool, err := sql.Open("sqlite3", file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		cs[name] = &transferORM{pool: pool, cfg: dbcontracts.Config{Driver: "SQLite", Database: file}, connections: cs}
	}
	migration := coredatabase.ScopedMigration{Signature: "calendar_transfer_fixture", Up: func(ctx context.Context, s schema.Schema) error {
		columns := []string{}
		for _, column := range table.Columns {
			kind := "TEXT"
			if column == "tenant_id" || column == "series_enrolled" {
				kind = "INTEGER"
			}
			columns = append(columns, column+" "+kind)
		}
		columns = append(columns, "PRIMARY KEY(tenant_id,id)")
		pool, _ := s.Orm().DB()
		_, err := pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS calendar_events ("+strings.Join(columns, ",")+")")
		return err
	}}
	cfg := &transferConfig{values: map[string]any{"labels.product": "", "database.default": "shared", "database.connections.shared": true, "database.connections.isolated": true, "tenancy.lock_directory": t.TempDir()}}
	fixtureCore := module.New([]byte(fmt.Sprintf("{\"schema\":2,\"key\":\"core\",\"package\":%q,\"version\":%q,\"core\":%q,\"title\":\"Core\",\"summary\":\"Storage fixture\"}", manifest.CorePackage, module.CoreVersion, "^"+module.CoreVersion)))
	fixtureCalendar := module.New([]byte(fmt.Sprintf("{\"schema\":2,\"key\":\"calendar\",\"package\":\"example.com/calendar\",\"version\":\"0.1.0\",\"core\":%q,\"title\":\"Calendar\",\"summary\":\"Storage fixture\",\"storage\":{\"scoped\":[\"calendar_events\"]}}", "^"+module.CoreVersion)))
	local := module.NewRegistry(fixtureCore, fixtureCalendar)
	coredatabase.ScopedMigrations.Add(local.Registrar("calendar"), migration)
	manager, err := storage.NewManager(cs["shared"], &transferSchema{o: cs["shared"]}, cfg, local)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's one scoped migration stands in for core's runner.
	manager.SetScopedMigrator(func(ctx context.Context, store coretenancy.Store, _ ...string) error {
		return migration.Up(ctx, &transferSchema{o: cs[store.Connection]})
	})
	ctx := context.Background()
	for _, name := range []string{"shared", "isolated"} {
		if err := manager.Prepare(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, seed := range []struct {
		tenant int
		mark   bool
	}{{1, true}, {2, false}} {
		if _, err := cs["shared"].pool.Exec("INSERT INTO calendar_events (tenant_id,id,title,series_enrolled) VALUES (?,?,?,?)", seed.tenant, "same-root", "Original private content", seed.mark); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "isolated"} {
		var marker bool
		if err := cs[name].pool.QueryRow("SELECT series_enrolled FROM calendar_events WHERE tenant_id=1 AND id='same-root'").Scan(&marker); err != nil || !marker {
			t.Fatalf("%s marker lost: %v %v", name, marker, err)
		}
	}
	var other int
	if err := cs["isolated"].pool.QueryRow("SELECT COUNT(*) FROM calendar_events WHERE tenant_id=2").Scan(&other); err != nil || other != 0 {
		t.Fatalf("cross tenant copy: %d %v", other, err)
	}
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err == nil {
		t.Fatal("existing target unexpectedly overwritten")
	}
}
