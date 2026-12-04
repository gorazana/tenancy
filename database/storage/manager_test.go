package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type testORM struct {
	orm.Orm
	pool           *sql.DB
	configuration  database.Config
	connections    map[string]*testORM
	reportedConfig *database.Config
}

func (o *testORM) Config() database.Config {
	if o.reportedConfig != nil {
		return *o.reportedConfig
	}
	return o.configuration
}
func (o *testORM) DB() (*sql.DB, error)           { return o.pool, nil }
func (o *testORM) Connection(name string) orm.Orm { return o.connections[name] }
func (o *testORM) Query() orm.Query               { return &testQuery{driver: o.configuration.Driver} }

type testQuery struct {
	orm.Query
	driver string
}

func (q *testQuery) Driver() string { return q.driver }

type testConfig struct {
	config.Config
	values map[string]any
}

func (c *testConfig) Get(key string, defaults ...any) any {
	if value, ok := c.values[key]; ok {
		return value
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return nil
}
func (c *testConfig) GetInt(key string, defaults ...int) int {
	if value, ok := c.values[key].(int); ok {
		return value
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return 0
}
func (c *testConfig) GetString(key string, defaults ...string) string {
	if value, ok := c.values[key]; ok {
		str, _ := value.(string)
		return str
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return ""
}

type testSchema struct {
	schema.Schema
	orm *testORM
}

func (s *testSchema) Connection(name string) schema.Schema {
	return &testSchema{orm: s.orm.connections[name]}
}
func (s *testSchema) Orm() orm.Orm { return s.orm }

type fixture struct {
	manager *Manager
	orm     *testORM
	config  *testConfig
	calls   map[string]int
}

func newFixture(t *testing.T, extra ...corecontracts.TenantTableDefinition) fixture {
	t.Helper()
	directory := t.TempDir()
	connections := map[string]*testORM{}
	for _, name := range []string{"shared", "isolated"} {
		filename := filepath.Join(directory, name+".sqlite")
		pool, err := sql.Open("sqlite3", "file:"+filename+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		connections[name] = &testORM{pool: pool, configuration: database.Config{Driver: "SQLite", Database: filename}}
	}
	root := connections["shared"]
	root.connections = connections
	connections["isolated"].connections = connections
	cfg := &testConfig{values: map[string]any{"database.default": "shared", "database.connections.shared": true, "database.connections.isolated": true, "tenancy.lock_directory": filepath.Join(directory, "locks")}}
	calls := map[string]int{}
	tables := []corecontracts.TenantTableDefinition{{Name: "notes", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"tenant_id", "id"}}}
	tables = append(tables, extra...)
	migration := fixtureMigration{Signature: "create_notes", Tables: tables, Up: func(ctx context.Context, schema schema.Schema) error {
		db := testOrmOf(schema.Orm())
		calls[db.configuration.Database]++
		_, err := db.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS notes (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))")
		if err != nil {
			return err
		}
		for _, table := range extra {
			switch table.Name {
			case "restore_receipts":
				_, err = db.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS restore_receipts (tenant_id INTEGER NOT NULL,operation_id TEXT NOT NULL,PRIMARY KEY(tenant_id,operation_id))")
			case "global_keys":
				_, err = db.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS global_keys (tenant_id INTEGER NOT NULL,id INTEGER PRIMARY KEY,value TEXT)")
			case "children":
				_, err = db.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS children (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,note_id INTEGER NOT NULL,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,note_id) REFERENCES notes(tenant_id,id))")
			}
			if err != nil {
				return err
			}
		}
		return nil
	}}
	manager, err := NewManager(root, &testSchema{orm: root}, cfg, fixtureRegistry(t, []fixtureMigration{migration}))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "isolated"} {
		if err := manager.Migrate(context.Background(), name); err != nil {
			t.Fatal(err)
		}
	}
	return fixture{manager, root, cfg, calls}
}

// scoped is a tenant's connection (tenancy's storage infrastructure is the
// one place that works on raw pools; tests seed and read rows through it).
func scoped(t *testing.T, m *Manager, name string) connection {
	t.Helper()
	c, err := m.connection(name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// upsert changes a tenant row by its id, or inserts it.
func upsert(ctx context.Context, c connection, tenantID uint, table string, values map[string]any) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		if key != "id" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	sets, args := []string{}, []any{}
	for _, key := range keys {
		args = append(args, values[key])
		sets = append(sets, key+" = "+c.placeholder(len(args)))
	}
	if len(sets) > 0 {
		args = append(args, tenantID, values["id"])
		res, err := c.pool.ExecContext(ctx, "UPDATE "+c.table(table)+" SET "+strings.Join(sets, ", ")+" WHERE tenant_id = "+c.placeholder(len(args)-1)+" AND id = "+c.placeholder(len(args)), args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
	}
	columns, holders, insert := []string{"tenant_id", "id"}, []string{c.placeholder(1), c.placeholder(2)}, []any{tenantID, values["id"]}
	for _, key := range keys {
		columns, insert = append(columns, key), append(insert, values[key])
		holders = append(holders, c.placeholder(len(insert)))
	}
	// Fixtures place explicit keys, including in identity columns; PostgreSQL
	// needs OVERRIDING SYSTEM VALUE for GENERATED ALWAYS AS IDENTITY, as the
	// transfer's copyTable does.
	overriding := ""
	if c.config.Driver == "PostgreSQL" {
		overriding = "OVERRIDING SYSTEM VALUE "
	}
	_, err := c.pool.ExecContext(ctx, "INSERT INTO "+c.table(table)+" ("+strings.Join(columns, ",")+") "+overriding+"VALUES ("+strings.Join(holders, ",")+")", insert...)
	return err
}
func put(t *testing.T, m *Manager, tenantID uint, connection, table string, values map[string]any) {
	t.Helper()
	if err := upsert(context.Background(), scoped(t, m, connection), tenantID, table, values); err != nil {
		t.Fatal(err)
	}
}
func valueFor(t *testing.T, m *Manager, tenantID uint, connection string) string {
	t.Helper()
	c := scoped(t, m, connection)
	var value string
	if err := c.pool.QueryRow("SELECT value FROM "+c.table("notes")+" WHERE tenant_id = "+c.placeholder(1)+" AND id = 1", tenantID).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}
func count(t *testing.T, m *Manager, tenantID uint, connection, table string) int {
	t.Helper()
	c := scoped(t, m, connection)
	var n int
	if err := c.pool.QueryRow("SELECT COUNT(*) FROM "+c.table(table)+" WHERE tenant_id = "+c.placeholder(1), tenantID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTenantDatabaseRequiresTrustedScope(t *testing.T) {
	f := newFixture(t)
	if _, err := f.manager.TenantDatabase(context.Background()); err == nil {
		t.Fatal("unscoped database access allowed")
	}
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "one"})
	put(t, f.manager, 2, "shared", "notes", map[string]any{"id": 1, "value": "two"})
	db, err := f.manager.TenantDatabase(tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(1)), "shared"))
	if err != nil || db.TenantID != 1 || db.Connection != "shared" {
		t.Fatalf("scope not carried: %+v", db)
	}
	if valueFor(t, f.manager, 1, "shared") != "one" || valueFor(t, f.manager, 2, "shared") != "two" {
		t.Fatal("tenant rows mixed")
	}
}

func TestMigrationsStayOnSelectedConnectionAndAreIdempotent(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"shared", "isolated"} {
		if err := f.manager.Migrate(context.Background(), name); err != nil {
			t.Fatal(err)
		}
	}
	for _, count := range f.calls {
		if count != 1 {
			t.Fatalf("migration repeated %d times", count)
		}
	}
	if f.config.GetString("database.default") != "shared" || f.manager.SharedConnection() != "shared" {
		t.Fatal("global connection changed")
	}
	if _, err := f.manager.TenantDatabase(tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(1)), "file:/arbitrary/database")); err == nil {
		t.Fatal("unconfigured connection accepted")
	}
	if _, err := f.orm.pool.Exec("CREATE TABLE unknown_data (tenant_id INTEGER, value TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Migrate(context.Background(), "shared"); err == nil || !strings.Contains(err.Error(), "missing from the migration registry") {
		t.Fatalf("unregistered tenant data ignored: %v", err)
	}
}

func TestTransferIsReversibleVerifiedAndTenantScoped(t *testing.T) {
	child := corecontracts.TenantTableDefinition{Name: "children", Columns: []string{"tenant_id", "id", "note_id"}, PrimaryKey: []string{"tenant_id", "id"}}
	f := newFixture(t, child)
	ctx := context.Background()
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "first"})
	put(t, f.manager, 2, "shared", "notes", map[string]any{"id": 1, "value": "second"})
	put(t, f.manager, 1, "shared", "children", map[string]any{"id": 1, "note_id": 1})
	put(t, f.manager, 3, "isolated", "notes", map[string]any{"id": 1, "value": "third"})
	if empty, err := f.manager.Empty(ctx, "isolated", 1); err != nil || !empty {
		t.Fatalf("target not empty: %v", err)
	}
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	if valueFor(t, f.manager, 1, "shared") != "first" || valueFor(t, f.manager, 1, "isolated") != "first" {
		t.Fatal("copy changed source or lost data")
	}
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err == nil {
		t.Fatal("nonempty transfer target overwritten")
	}
	put(t, f.manager, 1, "isolated", "notes", map[string]any{"id": 1, "value": "stale"})
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", true); err != nil {
		t.Fatal(err)
	}
	if valueFor(t, f.manager, 1, "isolated") != "first" {
		t.Fatal("resume did not verify/rebuild target")
	}
	if err := f.manager.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatal(err)
	}
	put(t, f.manager, 1, "isolated", "notes", map[string]any{"id": 1, "value": "returned"})
	if err := f.manager.Copy(ctx, 1, "isolated", "shared", false); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Cleanup(ctx, "isolated", 1); err != nil {
		t.Fatal(err)
	}
	if valueFor(t, f.manager, 1, "shared") != "returned" || valueFor(t, f.manager, 2, "shared") != "second" || valueFor(t, f.manager, 3, "isolated") != "third" {
		t.Fatal("reverse transfer leaked or lost data")
	}
	if empty, err := f.manager.Empty(ctx, "isolated", 1); err != nil || !empty {
		t.Fatalf("cleanup failed: %v", err)
	}
	if err := f.manager.Copy(ctx, 0, "shared", "isolated", false); err == nil {
		t.Fatal("zero tenant transfer accepted")
	}
}

func TestGlobalPrimaryKeyCollisionDoesNotModifyAnotherTenant(t *testing.T) {
	global := corecontracts.TenantTableDefinition{Name: "global_keys", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"id"}}
	f := newFixture(t, global)
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "source"})
	put(t, f.manager, 1, "shared", "global_keys", map[string]any{"id": 1, "value": "source"})
	put(t, f.manager, 2, "isolated", "global_keys", map[string]any{"id": 1, "value": "protected"})
	if err := f.manager.Copy(context.Background(), 1, "shared", "isolated", false); err == nil {
		t.Fatal("conflicting transfer committed")
	}
	if empty, err := f.manager.Empty(context.Background(), "isolated", 1); err != nil || !empty {
		t.Fatalf("partial target transaction survived: %v", err)
	}
	protected := scoped(t, f.manager, "isolated")
	var value string
	if err := protected.pool.QueryRow("SELECT value FROM global_keys WHERE tenant_id = 2 AND id = 1").Scan(&value); err != nil || value != "protected" {
		t.Fatalf("other tenant was modified: %v %v", value, err)
	}
	if valueFor(t, f.manager, 1, "shared") != "source" {
		t.Fatal("failed copy damaged source")
	}
}

func TestTransferRejectsAliasedPhysicalDatabaseAndUnregisteredColumns(t *testing.T) {
	f := newFixture(t)
	f.config.values["database.connections.alias"] = true
	f.orm.connections["alias"] = f.orm.connections["shared"]
	if err := f.manager.Copy(context.Background(), 1, "shared", "alias", false); err == nil {
		t.Fatal("same physical database copied")
	}
	if _, err := f.orm.pool.Exec("ALTER TABLE notes ADD COLUMN hidden TEXT"); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Copy(context.Background(), 1, "shared", "isolated", false); err == nil || !strings.Contains(err.Error(), "columns missing") {
		t.Fatalf("omitted columns silently lost: %v", err)
	}
}

func TestConcurrentScopesNeverSwitchGlobalDatabase(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i, name := range []string{"shared", "isolated"} {
		wg.Add(1)
		go func(id uint, name string) {
			defer wg.Done()
			ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(id)), name)
			db, err := f.manager.TenantDatabase(ctx)
			if err != nil {
				errs <- err
				return
			}
			c, err := f.manager.connection(db.Connection)
			if err != nil {
				errs <- err
				return
			}
			for row := 1; row <= 20; row++ {
				if err := upsert(ctx, c, db.TenantID, "notes", map[string]any{"id": row, "value": fmt.Sprint(id)}); err != nil {
					errs <- err
					return
				}
			}
		}(uint(i+1), name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for i, name := range []string{"shared", "isolated"} {
		if n := count(t, f.manager, uint(i+1), name, "notes"); n != 20 {
			t.Fatalf("concurrent scope count %d", n)
		}
	}
	if f.config.GetString("database.default") != "shared" {
		t.Fatal("global connection mutated")
	}
}

func TestTenantForeignKeysRequireOwnershipInConstraint(t *testing.T) {
	for _, reference := range []string{"notes(id)", "users(id)"} {
		t.Run(reference, func(t *testing.T) {
			f := newFixture(t)
			migration := fixtureMigration{Signature: "unsafe_relation", Tables: []corecontracts.TenantTableDefinition{{Name: "unsafe_children", Columns: []string{"tenant_id", "id", "note_id"}, PrimaryKey: []string{"tenant_id", "id"}}}, Up: func(ctx context.Context, s schema.Schema) error {
				_, err := testOrmOf(s.Orm()).pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS unsafe_children (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,note_id INTEGER,PRIMARY KEY(tenant_id,id),FOREIGN KEY(note_id) REFERENCES "+reference+")")
				return err
			}}
			manager, err := NewManager(f.orm, &testSchema{orm: f.orm}, f.config, fixtureRegistry(t, append(f.fixtureMigrations(), migration)))
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.Migrate(context.Background(), "shared"); err == nil {
				t.Fatal("unsafe cross-tenant or landlord foreign key accepted")
			}
		})
	}
}

func TestInterruptedTenantMigrationCanBeRetried(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	migration := fixtureMigration{Signature: "retryable_create", Tables: []corecontracts.TenantTableDefinition{{Name: "retry_notes", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"tenant_id", "id"}}}, Up: func(ctx context.Context, s schema.Schema) error {
		attempts++
		_, err := testOrmOf(s.Orm()).pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS retry_notes (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))")
		if attempts == 1 {
			cancel()
		}
		return err
	}}
	manager, err := NewManager(f.orm, &testSchema{orm: f.orm}, f.config, fixtureRegistry(t, append(f.fixtureMigrations(), migration)))
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Migrate(ctx, "shared"); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted migration error: %v", err)
	}
	if err := manager.Migrate(context.Background(), "shared"); err != nil {
		t.Fatalf("migration cannot resume after DDL completed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("migration was not retried: %d", attempts)
	}
}

func TestNamedConnectionDoesNotTrustCachedParentConfiguration(t *testing.T) {
	f := newFixture(t)
	// Goravel v1.18 returns its parent's Config on a cache hit, even though
	// Query.Driver and DB still belong to the selected named connection.
	isolated := f.orm.connections["isolated"]
	isolated.configuration.Driver = "PostgreSQL"
	isolated.reportedConfig = &f.orm.configuration
	f.config.values["database.connections.isolated.schema"] = "tenant"
	f.config.values["database.connections.isolated.prefix"] = "member_"
	manager, err := NewManager(f.orm, &testSchema{orm: f.orm}, f.config, fixtureRegistry(t, f.fixtureMigrations()))
	if err != nil {
		t.Fatal(err)
	}
	selected, err := manager.connection("isolated")
	if err != nil {
		t.Fatal(err)
	}
	if selected.config.Connection != "isolated" || selected.config.Driver != "PostgreSQL" || selected.config.Schema != "tenant" || selected.config.Prefix != "member_" || selected.pool != isolated.pool {
		t.Fatalf("named connection borrowed parent configuration: %+v", selected.config)
	}
}

func TestDeclaredLandlordTablesAreNotTenantTables(t *testing.T) {
	f := newFixture(t)
	if _, err := f.orm.pool.Exec("CREATE TABLE job_runs (id TEXT PRIMARY KEY, tenant_id INTEGER NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Migrate(context.Background(), "shared"); err == nil || !strings.Contains(err.Error(), "missing from the migration registry") {
		t.Fatalf("undeclared landlord table: %v", err)
	}
	if err := f.manager.DeclareLandlord("notes"); err == nil {
		t.Fatal("a tenant table was declared as a landlord table")
	}
	if err := f.manager.DeclareLandlord("job_runs"); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Migrate(context.Background(), "shared"); err != nil {
		t.Fatal(err)
	}
}

// PERF-F15c: a connection already built is looked up without any lock, so
// building another one (which holds m.connectionMu, Ping included) never
// delays it.
func TestCachedConnectionLookupTakesNoLock(t *testing.T) {
	f := newFixture(t)
	scope := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(1)), "isolated")
	f.manager.connectionMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := f.manager.TenantDatabase(scope)
		done <- err
	}()
	select {
	case err := <-done:
		f.manager.connectionMu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		f.manager.connectionMu.Unlock()
		t.Fatal("a cached lookup waited for the build lock")
	}
}

// closeProbe is a connector whose Close (called by sql.DB.Close) reports
// whether the name was still published.
type closeProbe struct {
	m         *Manager
	name      string
	closed    bool
	published bool
}

func (p *closeProbe) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("not used")
}
func (p *closeProbe) Driver() driver.Driver { return nil }
func (p *closeProbe) Close() error {
	_, p.published = p.m.cachedConnection(p.name)
	p.closed = true
	return nil
}

// forget unpublishes a name before closing its pool, so no lookup is handed
// a closed pool; a snapshot read earlier is never changed.
func TestForgetUnpublishesBeforeClose(t *testing.T) {
	f := newFixture(t)
	probe := &closeProbe{m: f.manager, name: "tdb_gone"}
	f.manager.connectionMu.Lock()
	f.manager.publishConnections(func(next map[string]connection) {
		next[probe.name] = connection{pool: sql.OpenDB(probe), config: database.Config{Driver: "SQLite"}}
	})
	f.manager.connectionMu.Unlock()
	before := f.manager.connections.Load()
	f.manager.forget(probe.name)
	if !probe.closed || probe.published {
		t.Fatalf("closed %v while still published %v", probe.closed, probe.published)
	}
	if _, ok := f.manager.cachedConnection(probe.name); ok {
		t.Fatal("a forgotten connection is still cached")
	}
	if _, ok := (*before)[probe.name]; !ok {
		t.Fatal("an earlier snapshot was changed in place")
	}
}

// Lookups, builds and forgets run concurrently without a data race.
func TestConcurrentLookupsAndForget(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	for g := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				name := []string{"shared", "isolated"}[(g+i)%2]
				if g%8 == 0 && i%5 == 0 {
					f.manager.forget("isolated")
					continue
				}
				scope := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(uint(g+1))), name)
				db, err := f.manager.TenantDatabase(scope)
				if err != nil && strings.Contains(err.Error(), "removed while it was being opened") {
					// A build that raced forget() is not published (PERF-F15d).
					continue
				}
				if err != nil || db.Connection != name || db.DB == nil {
					t.Errorf("TenantDatabase(%s) = %+v, %v", name, db, err)
					return
				}
				f.manager.connectionSchema(name)
			}
		}()
	}
	wg.Wait()
}

// testOrmOf unwraps the connection-configured ORM tenant migrations receive.
func testOrmOf(o orm.Orm) *testORM {
	if configured, ok := o.(configuredOrm); ok {
		o = configured.Orm
	}
	return o.(*testORM)
}
