package storage

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/kernel/errs"
)

var retiredNames = []string{"old_lists", "old_items"}

func signatures(t *testing.T, c connection) []string {
	t.Helper()
	rows, err := c.pool.QueryContext(context.Background(), "SELECT signature FROM "+c.table("core_scoped_migrations")+" ORDER BY signature")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var signature string
		if err := rows.Scan(&signature); err != nil {
			t.Fatal(err)
		}
		out = append(out, signature)
	}
	return out
}

// purgeScenario is the RS2-3.4 storage contract on either engine: counts,
// one organisation's rows only, a shared table dropped only after its last
// organisation, children before parents, and the migration history cleaned.
func purgeScenario(t *testing.T, m *Manager, shared, isolated connection, ctx context.Context) {
	t.Helper()
	run(t, shared, "INSERT INTO "+shared.table("core_scoped_migrations")+" (signature) VALUES ('create_old_tables')")
	// Organisation 1 moved its retired rows into the isolated store earlier.
	if err := m.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	run(t, isolated, "INSERT INTO "+isolated.table("core_scoped_migrations")+" (signature) VALUES ('create_old_tables')")

	counts, err := m.ModuleRows(ctx, "shared", 0, retiredNames)
	if err != nil || !maps.Equal(counts, map[string]int64{"old_lists": 3, "old_items": 3}) {
		t.Fatalf("shared totals = %v, %v", counts, err)
	}
	counts, err = m.ModuleRows(ctx, "shared", 2, retiredNames)
	if err != nil || !maps.Equal(counts, map[string]int64{"old_lists": 1, "old_items": 1}) {
		t.Fatalf("organisation 2 counts = %v, %v", counts, err)
	}
	// Counting changes nothing.
	if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("counting changed rows: %v", got)
	}

	// Organisation 1 in the shared store: only its rows go, children first
	// (the foreign key would refuse the parent otherwise).
	deleted, err := m.PurgeModuleRows(ctx, "shared", 1, retiredNames)
	if err != nil || !maps.Equal(deleted, map[string]int64{"old_lists": 2, "old_items": 2}) {
		t.Fatalf("deleted = %v, %v", deleted, err)
	}
	if got := rowsOf(t, shared, "old_items", 2, "id", "list_id", "body"); !slices.Equal(got, []string{"10|1|other item"}) {
		t.Fatalf("another organisation's rows changed: %v", got)
	}
	if got := rowsOf(t, shared, "old_lists", 2, "id", "title"); !slices.Equal(got, []string{"1|other organisation"}) {
		t.Fatalf("another organisation's rows changed: %v", got)
	}
	if got := rowsOf(t, isolated, "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("a purge in one store reached another store: %v", got)
	}
	// Running it again deletes nothing more: an interrupted purge resumes.
	if again, err := m.PurgeModuleRows(ctx, "shared", 1, retiredNames); err != nil || again["old_lists"] != 0 || again["old_items"] != 0 {
		t.Fatalf("second purge = %v, %v", again, err)
	}

	// The shared tables stay while organisation 2 still has rows.
	dropped, remaining, err := m.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"})
	if err != nil || len(dropped) != 0 || !maps.Equal(remaining, map[string]int64{"old_lists": 1, "old_items": 1}) {
		t.Fatalf("a shared table with another organisation's rows: dropped %v, remaining %v, %v", dropped, remaining, err)
	}
	if !hasTable(t, shared, "old_lists") || !hasTable(t, shared, "old_items") || !slices.Contains(signatures(t, shared), "create_old_tables") {
		t.Fatal("a refused drop changed the store")
	}
	if got := rowsOf(t, shared, "old_items", 2, "id"); len(got) != 1 {
		t.Fatalf("a refused drop deleted rows: %v", got)
	}

	// After the last organisation the tables go, with their history.
	if _, err := m.PurgeModuleRows(ctx, "shared", 2, retiredNames); err != nil {
		t.Fatal(err)
	}
	dropped, remaining, err = m.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"})
	if err != nil || !slices.Equal(dropped, []string{"old_items", "old_lists"}) || len(remaining) != 0 {
		t.Fatalf("dropped %v, remaining %v, %v", dropped, remaining, err)
	}
	if hasTable(t, shared, "old_lists") || hasTable(t, shared, "old_items") {
		t.Fatal("retired tables survived the drop")
	}
	if slices.Contains(signatures(t, shared), "create_old_tables") {
		t.Fatal("the dropped tables' migration history survived")
	}
	// Registered tables, their history and the store stay valid.
	if !hasTable(t, shared, "notes") || len(signatures(t, shared)) == 0 {
		t.Fatal("the purge reached registered tables or their history")
	}
	if err := m.Prepare(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if counts, err := m.ModuleRows(ctx, "shared", 0, retiredNames); err != nil || len(counts) != 0 {
		t.Fatalf("counts after the drop = %v, %v", counts, err)
	}
	// Dropping again is a no-op.
	if dropped, remaining, err := m.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"}); err != nil || len(dropped) != 0 || len(remaining) != 0 {
		t.Fatalf("second drop: %v %v %v", dropped, remaining, err)
	}

	// The isolated store holds data-only copies: rows, tables, history and
	// the copy records all go.
	if _, err := m.PurgeModuleRows(ctx, "isolated", 1, retiredNames); err != nil {
		t.Fatal(err)
	}
	if dropped, _, err := m.DropModuleTables(ctx, "isolated", retiredNames, []string{"create_old_tables"}); err != nil || len(dropped) != 2 {
		t.Fatalf("isolated drop: %v, %v", dropped, err)
	}
	if copies, err := m.RetainedCopies(ctx, "isolated"); err != nil || len(copies) != 0 {
		t.Fatalf("copy records survived: %v, %v", copies, err)
	}
	if hasTable(t, isolated, "old_lists") || slices.Contains(signatures(t, isolated), "create_old_tables") {
		t.Fatal("the isolated store kept purged tables or history")
	}
	if err := m.Prepare(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeDeletesOneOrganisationAndDropsAfterTheLast(t *testing.T) {
	f := retiredFixture(t)
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	purgeScenario(t, f.manager, shared, isolated, context.Background())
}

func TestPostgreSQLPurgeDeletesOneOrganisationAndDropsAfterTheLast(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	purgeScenario(t, manager, stores["shared"], stores["isolated"], ctx)
}

// Only tables known as tenant data can be named. The shared store often is
// the landlord database: a landlord or framework table must be unreachable.
func TestPurgeRefusesTablesThatAreNotTenantData(t *testing.T) {
	f := retiredFixture(t)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	seedRetired(t, shared)
	run(t, shared, "CREATE TABLE job_runs (id TEXT PRIMARY KEY, tenant_id INTEGER NOT NULL)")
	run(t, shared, "INSERT INTO job_runs (id,tenant_id) VALUES ('kept',1)")
	run(t, shared, "CREATE TABLE identity_accounts (id INTEGER PRIMARY KEY, email TEXT)")
	run(t, shared, "INSERT INTO identity_accounts (id,email) VALUES (1,'kept@example.test')")
	if err := f.manager.DeclareLandlord("job_runs", "identity_accounts"); err != nil {
		t.Fatal(err)
	}
	for name, tables := range map[string][]string{
		"declared landlord table": {"job_runs"}, "provider landlord table": {"identity_accounts"}, "reserved table": {"tenants"}, "migration history": {"core_scoped_migrations"},
		"unknown table": {"stray_rows"}, "not an identifier": {`old_lists"; DROP TABLE notes; --`}, "listed twice": {"old_lists", "old_lists"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.manager.ModuleRows(ctx, "shared", 0, tables); err == nil {
				t.Error("counted")
			}
			if _, err := f.manager.PurgeModuleRows(ctx, "shared", 1, tables); err == nil {
				t.Error("rows deleted")
			}
			if _, _, err := f.manager.DropModuleTables(ctx, "shared", tables, nil); err == nil {
				t.Error("dropped")
			}
		})
	}
	if _, err := f.manager.PurgeModuleRows(ctx, "shared", 0, retiredNames); err == nil {
		t.Error("a purge without an organisation was accepted")
	}
	var kept int
	if err := shared.pool.QueryRow("SELECT (SELECT COUNT(*) FROM job_runs) + (SELECT COUNT(*) FROM identity_accounts) + (SELECT COUNT(*) FROM notes) + (SELECT COUNT(*) FROM old_lists)").Scan(&kept); err != nil || kept != 5 {
		t.Fatalf("refused purges changed rows: %d, %v", kept, err)
	}
	// A retired name whose table lost tenant_id is not tenant data either.
	run(t, shared, "DROP TABLE old_items")
	run(t, shared, "CREATE TABLE old_items (id INTEGER PRIMARY KEY, body TEXT)")
	if _, err := f.manager.PurgeModuleRows(ctx, "shared", 1, retiredNames); err == nil || !strings.Contains(err.Error(), "no tenant_id column") {
		t.Fatalf("a table without tenant_id was purged: %v", err)
	}
	if got := rowsOf(t, shared, "old_lists", 1, "id"); len(got) != 2 {
		t.Fatalf("a refused purge deleted rows: %v", got)
	}
}

// An installed module's signatures are still registered: core's ForgetScoped
// refuses them (ADR-23 R61.3), so its emptied tables and history stay.
func TestPurgeOfRegisteredTablesIsRefusedByCore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "one"})
	if _, err := f.manager.PurgeModuleRows(ctx, "shared", 1, []string{"notes"}); err != nil {
		t.Fatal(err)
	}
	dropped, _, err := f.manager.DropModuleTables(ctx, "shared", []string{"notes"}, []string{"create_notes"})
	if !errs.Is(err, "core.database.scoped_migration_registered") || len(dropped) != 0 {
		t.Fatalf("dropped %v, %v; want core's refusal", dropped, err)
	}
	if !hasTable(t, shared, "notes") || !slices.Contains(signatures(t, shared), "create_notes") {
		t.Fatal("a refused purge dropped the registered table or its history")
	}
}

// ADR-23 R61.3: the purge forgets signatures through core, only once the
// tables are empty, before it drops them; a failure there keeps the tables.
func TestDropModuleTablesForgetsThroughCoreBeforeTheDrop(t *testing.T) {
	t.Cleanup(func() { forgetCalls, forgetHook = nil, nil })
	f := retiredFixture(t)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	seedRetired(t, shared)
	run(t, shared, "INSERT INTO "+shared.table(coredatabase.ScopedMigrationsTable)+" (signature) VALUES ('create_old_tables')")
	forgetCalls = nil
	if _, remaining, err := f.manager.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"}); err != nil || len(remaining) == 0 || len(forgetCalls) != 0 {
		t.Fatalf("rows remaining: %v, %v, %d forget calls; want none", remaining, err, len(forgetCalls))
	}
	for _, tenant := range []uint{1, 2} {
		if _, err := f.manager.PurgeModuleRows(ctx, "shared", tenant, retiredNames); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("forget failed")
	forgetHook = func(c connection) error { return failure }
	if _, _, err := f.manager.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"}); !errors.Is(err, failure) {
		t.Fatalf("DropModuleTables = %v; want the forget failure", err)
	}
	if !hasTable(t, shared, "old_lists") || !hasTable(t, shared, "old_items") {
		t.Fatal("tables dropped although forgetting failed")
	}
	forgetCalls = nil
	forgetHook = func(c connection) error {
		if !hasTable(t, c, "old_lists") || !hasTable(t, c, "old_items") {
			return errors.New("tables dropped before the signatures were forgotten")
		}
		return nil
	}
	dropped, _, err := f.manager.DropModuleTables(ctx, "shared", retiredNames, []string{"create_old_tables"})
	if err != nil || len(dropped) != 2 {
		t.Fatalf("dropped %v, %v", dropped, err)
	}
	if len(forgetCalls) != 1 || forgetCalls[0].store != (coretenancy.Store{Connection: "shared", Prefix: shared.config.Prefix}) || !slices.Equal(forgetCalls[0].signatures, []string{"create_old_tables"}) {
		t.Fatalf("forget calls %+v; want one for the shared store", forgetCalls)
	}
	if slices.Contains(signatures(t, shared), "create_old_tables") {
		t.Fatal("the signature survived")
	}
}
