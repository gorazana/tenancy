package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/schema"
	goravelgorm "github.com/goravel/framework/database/gorm"
	frameworkorm "github.com/goravel/framework/database/orm"
	frameworkschema "github.com/goravel/framework/database/schema"
	frameworkfoundation "github.com/goravel/framework/foundation"
	"github.com/goravel/sqlite"
	"github.com/gorazana/core/testing/fakes"
	"github.com/gorazana/tenancy/database/migrations/landlord"
	"github.com/gorazana/tenancy/database/migrations/scoped"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Use the pinned schema grammar, ORM query and actual SQLite database.
// Only the driver descriptor is supplied directly to avoid a global boot
// for each disposable selected store.
type sqliteProfileDriver struct {
	driver.Driver
	cfg database.Config
}

func (d sqliteProfileDriver) Pool() database.Pool {
	return database.Pool{Writers: []database.Config{d.cfg}}
}
func (d sqliteProfileDriver) Grammar() driver.Grammar {
	return sqlite.NewGrammar(nil, d.cfg.Prefix)
}
func (sqliteProfileDriver) Processor() driver.Processor { return sqlite.NewProcessor() }

func profileStore(t *testing.T, prefix string) (schema.Schema, *sql.DB) {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "preferences.sqlite")
	db, err := gormio.Open(sqlite.Open(filename), &gormio.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	cfg := database.Config{Driver: "SQLite", Connection: "selected", Database: filename, Prefix: prefix}
	descriptor := sqliteProfileDriver{cfg: cfg}
	query := goravelgorm.NewQuery(context.Background(), nil, cfg, db, descriptor.Grammar(), nil, nil, nil, nil)
	orm := frameworkorm.NewOrm(context.Background(), nil, cfg.Connection, cfg, query, nil, nil, nil, nil, nil)
	s, err := frameworkschema.NewSchema(nil, nil, orm, descriptor, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, pool
}

func exec(t *testing.T, db *sql.DB, statement string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), statement, args...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func snapshot(t *testing.T, db *sql.DB, query string) [][]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var values [][]string
	for rows.Next() {
		cells := make([]string, len(columns))
		args := make([]any, len(columns))
		for i := range cells {
			args[i] = &cells[i]
		}
		if err := rows.Scan(args...); err != nil {
			t.Fatal(err)
		}
		values = append(values, cells)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

func TestRenameProfileWorkspacePreservesPreferences(t *testing.T) {
	for _, member := range []bool{false, true} {
		for _, prefix := range []string{"", "app_"} {
			t.Run(fmt.Sprintf("member=%t/prefix=%q", member, prefix), func(t *testing.T) {
				s, db := profileStore(t, prefix)
				// The scoped migration must not read the installation
				// facade; the installation migration uses the boot app.
				app := fakes.App(t)
				otherSchema, _ := profileStore(t, "other_")
				if member {
					app.Instance(binding.Schema, otherSchema)
				} else {
					app.Instance(binding.Schema, s)
				}
				previous := frameworkfoundation.App
				frameworkfoundation.App = app
				t.Cleanup(func() { frameworkfoundation.App = previous })
				migrate := func() error {
					if member {
						return scoped.RenameProfileWorkspace(t.Context(), s)
					}
					return (&landlord.RenameProfileWorkspace{}).Up()
				}

				// Core's workspace migrations can be absent in a store.
				if err := migrate(); err != nil {
					t.Fatalf("absent tables: %v", err)
				}

				base := prefix + "workspace_"
				scopeCols, scopeValues, scopeOrder, scopePK := "", "", "", ""
				if member {
					base = prefix + "member_workspace_"
					scopeCols = "tenant_id INTEGER NOT NULL,"
					scopeValues = "1,"
					scopeOrder = "tenant_id,"
					scopePK = "tenant_id,"
				}
				for _, item := range []struct{ table, value string }{
					{"pins", "position"}, {"visits", "visited_at"},
				} {
					table := base + item.table
					// The installation visit is a timestamp; use an
					// ISO timestamp payload to ensure it survives verbatim.
					kind, old, existing, other, similar := "INTEGER", "7", "12", "23", "33"
					if item.table == "visits" {
						if member {
							old, existing, other, similar = "1796490000", "1796490123", "1796490456", "1796490789"
						} else {
							kind, old, existing, other, similar = "TEXT", "2026-11-15T12:34:56Z", "2026-11-21T10:00:00Z", "2026-11-01T08:00:00Z", "2026-11-04T09:00:00Z"
						}
					}
					exec(t, db, "CREATE TABLE "+table+" ("+scopeCols+"user_id INTEGER NOT NULL,app_key TEXT NOT NULL,"+item.value+" "+kind+" NOT NULL, PRIMARY KEY("+scopePK+"user_id,app_key))")
					insert := func(identity, key, value string) {
						exec(t, db, "INSERT INTO "+table+" VALUES ("+identity+",?,?)", key, value)
					}
					insert(scopeValues+"7", "tenant-profile", old)
					insert(scopeValues+"8", "tenant-profile", old)
					insert(scopeValues+"8", "tenancy-profile", existing)
					insert(scopeValues+"7", "other-app", other)
					insert(scopeValues+"7", "tenant-profile-x", similar)
					if member {
						// Same user and new key in another tenant must
						// not supersede the first tenant's old row.
						insert("2,7", "tenancy-profile", existing)
					}
				}
				settings := base + "settings"
				exec(t, db, "CREATE TABLE "+settings+" ("+scopeCols+"user_id INTEGER NOT NULL,settings TEXT NOT NULL,updated_at INTEGER NOT NULL,PRIMARY KEY("+scopePK+"user_id))")
				oldJSON := `{"order":["other-app","tenant-profile","tenant-profile-x"],"hidden_apps":["tenant-profile","other-app"],"theme":"dark"}`
				newJSON := `{"order":["other-app","tenancy-profile","tenant-profile-x"],"hidden_apps":["tenancy-profile","other-app"],"theme":"dark"}`
				untouched := `{"order":["tenant-profile-x","other-app"],"hidden_apps":["other-app"]}`
				exec(t, db, "INSERT INTO "+settings+" VALUES ("+scopeValues+"7,?,?)", oldJSON, 11)
				exec(t, db, "INSERT INTO "+settings+" VALUES ("+scopeValues+"9,?,?)", untouched, 19)
				if member {
					exec(t, db, "INSERT INTO "+settings+" VALUES (2,7,?,?)", untouched, 22)
				}
				// Include a similarly named table outside the configured
				// prefix, to prove raw SQL is bound to the selected profile.
				if prefix != "" {
					exec(t, db, "CREATE TABLE "+base[len(prefix):]+"pins (app_key TEXT)")
					exec(t, db, "INSERT INTO "+base[len(prefix):]+"pins VALUES (?)", "tenant-profile")
				}
				pinsSQL := "SELECT " + scopeOrder + "user_id,app_key,position FROM " + base + "pins ORDER BY " + scopeOrder + "user_id,app_key"
				visitsSQL := "SELECT " + scopeOrder + "user_id,app_key,visited_at FROM " + base + "visits ORDER BY " + scopeOrder + "user_id,app_key"
				settingsSQL := "SELECT " + scopeOrder + "user_id,settings,updated_at FROM " + settings + " ORDER BY " + scopeOrder + "user_id"
				schemaSQL := "SELECT name,sql FROM sqlite_master WHERE type='table' ORDER BY name"
				beforeSchema := snapshot(t, db, schemaSQL)
				if err := migrate(); err != nil {
					t.Fatal(err)
				}
				row := func(tenant, user, key, value string) []string {
					if member {
						return []string{tenant, user, key, value}
					}
					return []string{user, key, value}
				}
				expectedPins := [][]string{row("1", "7", "other-app", "23"), row("1", "7", "tenancy-profile", "7"), row("1", "7", "tenant-profile-x", "33"), row("1", "8", "tenancy-profile", "12")}
				expectedVisits := [][]string{}
				if member {
					expectedVisits = [][]string{row("1", "7", "other-app", "1796490456"), row("1", "7", "tenancy-profile", "1796490000"), row("1", "7", "tenant-profile-x", "1796490789"), row("1", "8", "tenancy-profile", "1796490123"), row("2", "7", "tenancy-profile", "1796490123")}
					expectedPins = append(expectedPins, row("2", "7", "tenancy-profile", "12"))
				} else {
					expectedVisits = [][]string{row("1", "7", "other-app", "2026-11-01T08:00:00Z"), row("1", "7", "tenancy-profile", "2026-11-15T12:34:56Z"), row("1", "7", "tenant-profile-x", "2026-11-04T09:00:00Z"), row("1", "8", "tenancy-profile", "2026-11-21T10:00:00Z")}
				}
				expectedSettings := [][]string{row("1", "7", newJSON, "11"), row("1", "9", untouched, "19")}
				if member {
					expectedSettings = append(expectedSettings, row("2", "7", untouched, "22"))
				}
				assert := func() {
					t.Helper()
					for _, check := range []struct {
						sql  string
						want [][]string
					}{{pinsSQL, expectedPins}, {visitsSQL, expectedVisits}, {settingsSQL, expectedSettings}, {schemaSQL, beforeSchema}} {
						if got := snapshot(t, db, check.sql); !reflect.DeepEqual(got, check.want) {
							t.Fatalf("%s\ngot:  %v\nwant: %v", check.sql, got, check.want)
						}
					}
					if prefix != "" {
						if got := snapshot(t, db, "SELECT app_key FROM "+base[len(prefix):]+"pins"); !reflect.DeepEqual(got, [][]string{{"tenant-profile"}}) {
							t.Fatalf("unselected prefix changed: %v", got)
						}
					}
				}
				assert()
				if err := migrate(); err != nil {
					t.Fatal(err)
				}
				assert()
			})
		}
	}
}
