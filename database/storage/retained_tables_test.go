package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"

	corecontracts "github.com/gorazana/core/contracts"
)

// These fixtures intentionally do not use Manager, migrations, framework boot,
// or the runtime ORM. Every database belongs to this test's temporary directory.
func retainedFixture(t *testing.T, filename string, statements ...string) {
	t.Helper()
	pool, err := sql.Open("sqlite3", filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		if _, err := pool.Exec(statement); err != nil {
			pool.Close()
			t.Fatalf("fixture statement: %v", err)
		}
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}

func retainedSQLString(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func retainedOptions(filename string) RetainedTableOptions {
	return RetainedTableOptions{
		Landlord: "landlord", Shared: "landlord",
		Connections: map[string]database.Config{"landlord": {Driver: "SQLite", Database: filename}},
		Timeout:     time.Second,
	}
}

func retainedResultKey(result corecontracts.RetainedTableResult) string {
	return fmt.Sprintf("%s/%s/%d/%s", result.Scope, result.Connection, result.TenantID, result.Placement)
}

func TestRetainedInspectorIncludesArchivedAndTransferPlacements(t *testing.T) {
	directory := t.TempDir()
	landlord := filepath.Join(directory, "landlord.sqlite")
	shared := filepath.Join(directory, "shared.sqlite")
	archived := filepath.Join(directory, "archived %# store.sqlite")
	pending := filepath.Join(directory, "pending.sqlite")
	cleanup := filepath.Join(directory, "cleanup.sqlite")
	const id = "11111111-1111-4111-8111-111111111111"
	const dynamic = "tdb_11111111111141118111111111111111"
	retainedFixture(t, landlord,
		`CREATE TABLE ll_tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE ll_tenant_databases (id TEXT, server TEXT, connection TEXT, engine TEXT, location TEXT)`,
		`CREATE TABLE ll_archive_settings (value TEXT)`,
		`INSERT INTO ll_archive_settings VALUES ('retained landlord data')`,
		`INSERT INTO ll_tenants VALUES (1, 'active', 'shared', '', ''), (2, 'archived', '`+dynamic+`', 'pending', 'cleanup'), (3, 'suspended', 'shared', '', '')`,
		`INSERT INTO ll_tenant_databases VALUES ('`+id+`', '', '`+dynamic+`', 'SQLite', `+retainedSQLString(archived)+`)`,
	)
	retainedFixture(t, shared, `CREATE TABLE sh_archive_items (tenant_id INTEGER, value TEXT)`, `INSERT INTO sh_archive_items VALUES (1, 'kept')`)
	retainedFixture(t, archived, `CREATE TABLE archive_items (tenant_id INTEGER, value TEXT)`, `INSERT INTO archive_items VALUES (2, 'archived data')`)
	retainedFixture(t, pending, `CREATE TABLE pp_archive_items (tenant_id INTEGER, value TEXT)`)
	retainedFixture(t, cleanup, `CREATE TABLE cc_unrelated (value TEXT)`)

	before := make(map[string][]byte)
	modes := make(map[string]os.FileMode)
	for _, filename := range []string{landlord, shared, archived, pending, cleanup} {
		if err := os.Chmod(filename, 0o640); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filename)
		if err != nil {
			t.Fatal(err)
		}
		modes[filename] = info.Mode().Perm()
		before[filename], err = os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
	}
	options := retainedOptions(landlord)
	options.Shared = "shared"
	options.Connections["landlord"] = database.Config{Driver: "SQLite", Database: landlord, Prefix: "ll_"}
	options.Connections["shared"] = database.Config{Driver: "SQLite", Database: shared, Prefix: "sh_"}
	options.Connections["pending"] = database.Config{Driver: "SQLite", Database: pending, Prefix: "pp_"}
	options.Connections["cleanup"] = database.Config{Driver: "SQLite", Database: cleanup, Prefix: "cc_"}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{
		Landlord: []string{"archive_settings", "missing_landlord"},
		Tenant:   []string{"archive_items", "missing_tenant"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"landlord/landlord/0/landlord":     true,
		"tenant/shared/0/shared":           true,
		"tenant/shared/1/current":          true,
		"tenant/" + dynamic + "/2/current": true,
		"tenant/pending/2/pending":         true,
		"tenant/cleanup/2/cleanup":         true,
		"tenant/shared/3/current":          true,
	}
	for _, result := range results {
		key := retainedResultKey(result)
		if !want[key] {
			t.Errorf("unexpected or duplicate result %q", key)
		}
		delete(want, key)
		if result.Err != nil {
			t.Errorf("%s: %v", key, result.Err)
			continue
		}
		present, missing := []string{"archive_items"}, []string{"missing_tenant"}
		if result.Scope == "landlord" {
			present, missing = []string{"archive_settings"}, []string{"missing_landlord"}
		} else if result.Connection == "cleanup" {
			present, missing = nil, []string{"archive_items", "missing_tenant"}
		}
		if !reflect.DeepEqual(result.Present, present) || !reflect.DeepEqual(result.Missing, missing) {
			t.Errorf("%s: present=%v missing=%v; want present=%v missing=%v", key, result.Present, result.Missing, present, missing)
		}
		if result.TenantID == 2 && result.TenantStatus != "archived" {
			t.Errorf("archived placement lost its status: %#v", result)
		}
	}
	if len(want) != 0 {
		t.Errorf("uninspected placements: %v", want)
	}
	for filename, original := range before {
		after, err := os.ReadFile(filename)
		if err != nil || !bytes.Equal(original, after) {
			t.Errorf("inspection changed database %s: %v", filepath.Base(filename), err)
		}
		info, err := os.Stat(filename)
		if err != nil || info.Mode().Perm() != modes[filename] {
			t.Errorf("inspection changed database mode: %v", err)
		}
	}
	// This rollback-journal fixture needs no WAL sidecars. WAL coordination is
	// covered separately; its file activity is permitted by the read-only port.
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 5 {
		t.Errorf("inspection created files or directories: %v (%v)", entries, err)
	}
}

func TestRetainedInspectorMissingLandlordDoesNotCreateAnything(t *testing.T) {
	directory := t.TempDir()
	filename := filepath.Join(directory, "missing-parent", "landlord.sqlite")
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Tenant: []string{"archive_items"}})
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing landlord must be an explicit error: results=%v err=%v", results, err)
	}
	for _, result := range results {
		if len(result.Missing) != 0 {
			t.Errorf("unavailable database reported absent tables: %#v", result)
		}
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("inspection created missing store or parent: %v (%v)", entries, err)
	}
}

func TestRetainedInspectorUnavailablePlacementsAreNotAbsentTables(t *testing.T) {
	directory := t.TempDir()
	landlord := filepath.Join(directory, "landlord.sqlite")
	missing := filepath.Join(directory, "missing", "tenant.sqlite")
	corrupt := filepath.Join(directory, "corrupt.sqlite")
	const dynamic = "tdb_22222222222242228222222222222222"
	retainedFixture(t, landlord,
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE tenant_databases (id TEXT, server TEXT, connection TEXT, engine TEXT, location TEXT)`,
		`CREATE TABLE archive_items (tenant_id INTEGER)`,
		`INSERT INTO tenants VALUES (1, 'archived', '`+dynamic+`', 'unknown', 'corrupt')`,
		`INSERT INTO tenant_databases VALUES ('22222222-2222-4222-8222-222222222222', '', '`+dynamic+`', 'SQLite', `+retainedSQLString(missing)+`)`,
	)
	if err := os.WriteFile(corrupt, []byte("not a SQLite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	options := retainedOptions(landlord)
	options.Connections["corrupt"] = database.Config{Driver: "SQLite", Database: corrupt}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Tenant: []string{"archive_items"}})
	if err != nil {
		t.Fatal(err)
	}
	failed := map[string]bool{dynamic: true, "unknown": true, "corrupt": true}
	for _, result := range results {
		if result.Placement == "shared" {
			if result.Err != nil || !reflect.DeepEqual(result.Present, []string{"archive_items"}) {
				t.Errorf("healthy shared store lost: %#v", result)
			}
			continue
		}
		if !failed[result.Connection] || result.Err == nil || len(result.Present)+len(result.Missing) != 0 {
			t.Errorf("unavailable store must remain unknown: %#v", result)
		}
		if result.Err != nil && strings.Contains(result.Err.Error(), directory) {
			t.Errorf("diagnostic leaked configured database path: %v", result.Err)
		}
		delete(failed, result.Connection)
	}
	if len(failed) != 0 {
		t.Errorf("unavailable placements were skipped: %v", failed)
	}
	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
		t.Errorf("missing isolated store parent was created: %v", err)
	}
}

func TestRetainedInspectorLandlordOnlyDoesNotNeedTenantMetadata(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	retainedFixture(t, filename, `CREATE TABLE archive_settings (value TEXT)`)
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Landlord: []string{"archive_settings"}})
	if err != nil || len(results) != 1 || results[0].Err != nil || !reflect.DeepEqual(results[0].Present, []string{"archive_settings"}) {
		t.Fatalf("landlord-only inspection unexpectedly needs tenant metadata: %v (%v)", results, err)
	}
}

func TestRetainedInspectorDefersInvalidSharedNameUntilTenantInspection(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	retainedFixture(t, filename,
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE archive_settings (value TEXT)`,
	)
	options := retainedOptions(filename)
	options.Shared = "postgres://account:must-remain-private@example.invalid/database"
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatalf("unused shared configuration blocked landlord construction: %v", err)
	}
	for _, tenant := range []bool{false, true} {
		request := corecontracts.RetainedTableRequest{Landlord: []string{"archive_settings"}}
		wantCount := 1
		if tenant {
			request.Tenant, wantCount = []string{"archive_items"}, 2
		}
		results, err := inspector.InspectRetainedTables(t.Context(), request)
		if err != nil || len(results) != wantCount || results[0].Err != nil || !reflect.DeepEqual(results[0].Present, []string{"archive_settings"}) {
			t.Fatalf("healthy landlord evidence lost (tenant request %v): %#v; %v", tenant, results, err)
		}
		if tenant && (results[1].Connection != "<invalid>" || results[1].Err == nil || len(results[1].Present)+len(results[1].Missing) != 0) {
			t.Errorf("selected malformed shared profile was not unavailable: %#v", results[1])
		}
		if strings.Contains(fmt.Sprint(results), "must-remain-private") {
			t.Fatal("malformed shared configuration was disclosed")
		}
	}
}

func TestRetainedInspectorCopiesProfileErrorsAndPreservesHealthyObservations(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	const sqliteID = "11111111-1111-4111-8111-111111111111"
	const sqliteName = "tdb_11111111111141118111111111111111"
	const postgresID = "22222222-2222-4222-8222-222222222222"
	const postgresName = "tdb_22222222222242228222222222222222"
	retainedFixture(t, filename,
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE tenant_databases (id TEXT, server TEXT, connection TEXT, engine TEXT, location TEXT)`,
		`CREATE TABLE archive_settings (value TEXT)`,
		`CREATE TABLE archive_items (tenant_id INTEGER)`,
		`INSERT INTO tenants VALUES (1, 'active', 'blocked', '', ''), (2, 'archived', '`+sqliteName+`', '`+postgresName+`', 'landlord')`,
		`INSERT INTO tenant_databases VALUES ('`+sqliteID+`', '', '`+sqliteName+`', 'SQLite', `+retainedSQLString(filename)+`), ('`+postgresID+`', 'extra', '`+postgresName+`', 'PostgreSQL', 'synthetic_database')`,
	)
	options := retainedOptions(filename)
	options.Shared = "blocked"
	options.Connections["blocked"] = options.Connections["landlord"]
	// An unusable server profile would fail locally before any network call,
	// but its recorded configuration problem must take priority even here.
	options.Connections["server"] = database.Config{Driver: "PostgreSQL"}
	options.Servers = map[string]string{"extra": "server"}
	problem := errors.New("synthetic-profile-secret")
	options.ConnectionErrors = map[string]error{"blocked": problem, sqliteName: problem, "server": problem}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	delete(options.ConnectionErrors, "blocked")
	delete(options.ConnectionErrors, sqliteName)
	options.ConnectionErrors["server"] = errors.New("replacement-secret")
	options.ConnectionErrors["landlord"] = errors.New("caller-added-error")

	results, err := inspector.InspectRetainedTables(t.Context(), corecontracts.RetainedTableRequest{
		Landlord: []string{"archive_settings"}, Tenant: []string{"archive_items"},
	})
	if err != nil || len(results) != 6 {
		t.Fatalf("partial inspection = %#v; %v", results, err)
	}
	healthy, unavailable := 0, 0
	for _, result := range results {
		if result.Connection == "landlord" {
			healthy++
			want := []string{"archive_items"}
			if result.Scope == "landlord" {
				want = []string{"archive_settings"}
			}
			if result.Err != nil || !reflect.DeepEqual(result.Present, want) || len(result.Missing) != 0 {
				t.Errorf("caller error-map mutation suppressed healthy evidence: %#v", result)
			}
			continue
		}
		unavailable++
		if result.Err == nil || !errors.Is(result.Err, problem) || !strings.Contains(result.Err.Error(), "configuration") || len(result.Present)+len(result.Missing) != 0 {
			t.Errorf("configured profile failure was bypassed or mutated: %#v", result)
		}
		if result.Err != nil && strings.Contains(result.Err.Error(), "secret") {
			t.Errorf("raw profile error reached public diagnostics: %v", result.Err)
		}
	}
	if healthy != 2 || unavailable != 4 {
		t.Errorf("healthy=%d unavailable=%d; want 2 and 4", healthy, unavailable)
	}
}

func TestRetainedInspectorMissingTenantMetadataIsAnEnumerationError(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	retainedFixture(t, filename, `CREATE TABLE archive_items (tenant_id INTEGER)`)
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	_, err = inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Tenant: []string{"archive_items"}})
	if err == nil || !strings.Contains(err.Error(), "enumerate") {
		t.Fatalf("unreadable tenant inventory must not mean zero tenants: %v", err)
	}
}

func TestRetainedInspectorCanceledBeforeOpen(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "missing.sqlite")
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = inspector.InspectRetainedTables(ctx, corecontracts.RetainedTableRequest{Tenant: []string{"archive_items"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was hidden: %v", err)
	}
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Errorf("canceled inspection created database: %v", err)
	}
}

func TestRetainedInspectorSQLiteOpenerIsActuallyReadOnly(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "data %#.sqlite")
	retainedFixture(t, filename, `CREATE TABLE archive_items (value TEXT)`, `INSERT INTO archive_items VALUES ('kept')`)
	u := sqliteFileURL(filename)
	u.RawQuery = "mode=rwc"
	pool, err := openRetainedDatabase(context.Background(), retainedProfile{config: database.Config{Driver: "SQLite", Dsn: u.String()}}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO archive_items VALUES ('must fail')`); err == nil {
		t.Fatal("inspection connection accepted a data write")
	}
	if _, err := pool.Exec(`CREATE TABLE must_not_exist (value TEXT)`); err == nil {
		t.Fatal("inspection connection accepted a schema write")
	}
	var count int
	if err := pool.QueryRow(`SELECT COUNT(*) FROM archive_items`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("read-only connection did not preserve data: count=%d err=%v", count, err)
	}
}

func TestRetainedInspectorDoesNotReportCredentialsInInvalidPlacement(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	retainedFixture(t, filename,
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE archive_items (tenant_id INTEGER)`,
		`INSERT INTO tenants VALUES (1, 'active', 'postgres://account:private-password@example.invalid/database', '', '')`,
	)
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Tenant: []string{"archive_items"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[1].Err == nil {
		t.Fatalf("invalid placement must be reported as unavailable: %v", results)
	}
	if strings.Contains(fmt.Sprint(results), "private-password") || strings.Contains(fmt.Sprint(results), "postgres://") {
		t.Fatal("diagnostic exposed a credential-bearing invalid connection name")
	}
}

func TestRetainedInspectorPostgresValueProfilePreservesCredentialsWithoutConnecting(t *testing.T) {
	profile := retainedProfile{config: database.Config{
		Driver: "PostgreSQL", Host: "example.invalid", Port: 5432,
		Database: "kept_data", Username: "owner", Password: "space ' @ ? & / secret",
		Schema: "product", Sslmode: "disable",
	}}
	config, err := retainedPostgresConfig(profile, time.Second)
	if err != nil {
		t.Fatalf("valid value profile could not be materialized: %v", err)
	}
	if config.Database != "kept_data" || config.Host != "example.invalid" || config.User != "owner" || config.Password != "space ' @ ? & / secret" {
		t.Fatal("value profile changed database location or credentials")
	}
	if config.RuntimeParams["default_transaction_read_only"] != "on" || config.ConnectTimeout > time.Second || config.RuntimeParams["statement_timeout"] != "1000" {
		t.Fatal("PostgreSQL inspection did not enforce bounded read-only configuration")
	}
}

func TestRetainedInspectorSQLiteCannotCreateAfterFileDisappears(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "existing.sqlite")
	retainedFixture(t, filename, `CREATE TABLE archive_items (value TEXT)`)
	dsn, err := retainedSQLiteDSN(database.Config{Driver: "SQLite", Database: filename}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filename); err != nil {
		t.Fatal(err)
	}
	pool, err := sqlitedriver.Open(dsn)
	if err == nil {
		defer pool.Close()
		err = pool.Ping()
	}
	if err == nil {
		t.Fatal("inspection opened a store that disappeared after the existence check")
	}
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatalf("inspection recreated a disappeared database: %v", err)
	}
}

func TestRetainedInspectorPostgresMetadataUsesExactDefaultSchemaWithoutConnecting(t *testing.T) {
	options := retainedOptions("unused")
	options.Connections["landlord"] = database.Config{Driver: "PostgreSQL", Dsn: "postgres://owner@example.invalid/data?search_path=other&sslmode=disable"}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	// Metadata enumeration and placement reads must target the same schema;
	// an inherited DSN search_path must not redirect the landlord tenant list.
	c := connection{config: inspector.options.Connections["landlord"]}
	if got := c.table("tenants"); got != `"public"."tenants"` {
		t.Fatalf("tenant metadata query is not tied to its catalog schema: %s", got)
	}
}

func TestRetainedInspectorDynamicPostgresReplacesServerDatabaseWithoutConnecting(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "landlord.sqlite")
	const dynamic = "tdb_33333333333343338333333333333333"
	retainedFixture(t, filename,
		`CREATE TABLE tenant_databases (id TEXT, server TEXT, connection TEXT, engine TEXT, location TEXT)`,
		`INSERT INTO tenant_databases VALUES ('33333333-3333-4333-8333-333333333333', 'extra', '`+dynamic+`', 'PostgreSQL', 'retained_tenant')`,
	)
	options := retainedOptions(filename)
	options.Servers = map[string]string{"extra": "server"}
	options.Connections["server"] = database.Config{
		Driver: "PostgreSQL", Dsn: "postgres://owner:synthetic-secret@example.invalid/administration?sslmode=disable&default_transaction_read_only=off&statement_timeout=0",
		Database: "ignored_fallback", Schema: "product", Prefix: "admin_",
	}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := openRetainedDatabase(context.Background(), retainedProfile{config: options.Connections["landlord"]}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	profile, err := inspector.resolve(context.Background(), tx, options.Connections["landlord"], dynamic)
	if err != nil {
		t.Fatal(err)
	}
	config, err := retainedPostgresConfig(profile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if config.Database != "retained_tenant" || config.Host != "example.invalid" || profile.config.Prefix != "" || profile.config.Schema != "product" {
		t.Fatal("dynamic profile did not preserve the server namespace while selecting the recorded tenant store")
	}
	if config.RuntimeParams["default_transaction_read_only"] != "on" || config.RuntimeParams["statement_timeout"] != "1000" {
		t.Fatal("server DSN disabled the diagnostic's read-only timeout constraints")
	}
	static, err := retainedPostgresConfig(retainedProfile{config: options.Connections["server"]}, time.Second)
	if err != nil || static.Database != "administration" {
		t.Fatal("dynamic resolution mutated the configured administrative profile or ignored static DSN precedence")
	}
}

func TestRetainedInspectorRefusesSQLiteInitializationStatements(t *testing.T) {
	directory := t.TempDir()
	filename := filepath.Join(directory, "existing.sqlite")
	retainedFixture(t, filename, `CREATE TABLE archive_items (value TEXT)`)
	u := sqliteFileURL(filename)
	u.RawQuery = url.Values{"_pragma": {"query_only(1); ATTACH DATABASE '" + filepath.Join(directory, "must-not-exist.sqlite") + "' AS extra"}}.Encode()
	options := retainedOptions(filename)
	options.Connections["landlord"] = database.Config{Driver: "SQLite", Dsn: u.String()}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	_, err = inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Landlord: []string{"archive_items"}})
	if err == nil {
		t.Fatal("inspection accepted arbitrary SQLite connection initialization")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("inspection executed SQLite initialization writes: %v (%v)", entries, err)
	}
}

// P5: each tenant store reports which requested migration signatures its
// tenant_migrations table records, so a store that lost every table of a
// retired module is still known to have held them.
func TestRetainedInspectorReportsRecordedTenantMigrations(t *testing.T) {
	directory := t.TempDir()
	landlord := filepath.Join(directory, "landlord.sqlite")
	shared := filepath.Join(directory, "shared.sqlite")
	lost := filepath.Join(directory, "lost.sqlite")
	fresh := filepath.Join(directory, "fresh.sqlite")
	retainedFixture(t, landlord,
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`INSERT INTO tenants VALUES (1, 'active', 'lost', '', ''), (2, 'active', 'fresh', '', '')`,
	)
	retainedFixture(t, shared, `CREATE TABLE old_items (tenant_id INTEGER, value TEXT)`,
		`CREATE TABLE tenant_migrations (signature VARCHAR(255) PRIMARY KEY)`, `INSERT INTO tenant_migrations VALUES ('m_old'), ('m_other')`)
	retainedFixture(t, lost, `CREATE TABLE tenant_migrations (signature VARCHAR(255) PRIMARY KEY)`, `INSERT INTO tenant_migrations VALUES ('m_old')`)
	retainedFixture(t, fresh, `CREATE TABLE unrelated (value TEXT)`)
	options := retainedOptions(landlord)
	options.Shared = "shared"
	for name, file := range map[string]string{"shared": shared, "lost": lost, "fresh": fresh} {
		options.Connections[name] = database.Config{Driver: "SQLite", Database: file}
	}
	inspector, err := NewRetainedTableInspector(options)
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{
		Landlord: []string{}, Tenant: []string{"old_items"}, TenantMigrations: []string{"m_old"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, result := range results {
		if result.Err != nil {
			t.Fatalf("%s: %v", retainedResultKey(result), result.Err)
		}
		got[retainedResultKey(result)] = result.Recorded
	}
	want := map[string][]string{
		"tenant/shared/0/shared": {"m_old"},
		"tenant/lost/1/current":  {"m_old"},
		"tenant/fresh/2/current": nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded = %v, want %v", got, want)
	}
}
