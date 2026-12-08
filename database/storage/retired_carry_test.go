package storage

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"slices"
	"strings"
	"testing"
)

// retiredFixture leaves a removed module's two tables (parent and child, with
// a tenant-owned foreign key) in the shared store only, as a store migrated
// before the removal holds them. The isolated store never had them.
func retiredFixture(t *testing.T, extra ...tenancycontracts.TenantTableDefinition) fixture {
	t.Helper()
	f := newFixture(t, extra...)
	retire(t, scoped(t, f.manager, "shared"), retiredParents, retiredChildren)
	if err := f.manager.DeclareRetired("old_lists", "old_items"); err != nil {
		t.Fatal(err)
	}
	return f
}

func run(t *testing.T, c connection, query string, args ...any) {
	t.Helper()
	if _, err := c.pool.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// rowsOf returns one tenant's rows of a table as text, in key order.
func rowsOf(t *testing.T, c connection, table string, tenantID uint, columns ...string) []string {
	t.Helper()
	rows, err := c.pool.QueryContext(context.Background(), "SELECT "+strings.Join(columns, ",")+" FROM "+c.table(table)+" WHERE tenant_id = "+c.placeholder(1)+" ORDER BY id", tenantID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(values))
		for i, value := range values {
			parts[i] = "<null>"
			if value.Valid {
				parts[i] = value.String
			}
		}
		out = append(out, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func hasTable(t *testing.T, c connection, name string) bool {
	t.Helper()
	present, err := c.hasTableOn(context.Background(), c.pool, name)
	if err != nil {
		t.Fatal(err)
	}
	return present
}

func seedRetired(t *testing.T, c connection) {
	t.Helper()
	run(t, c, "INSERT INTO "+c.table("old_lists")+" (tenant_id,id,title) VALUES (1,1,'first list'),(1,2,NULL),(2,1,'other organisation')")
	run(t, c, "INSERT INTO "+c.table("old_items")+" (tenant_id,id,list_id,body) VALUES (1,10,1,'first item'),(1,11,2,'second item'),(2,10,1,'other item')")
}

// RS2-3.2: a move carries a removed module's rows. The target store was
// created after the removal, so it receives data-only copies; the source
// keeps every other organisation's rows.
func TestTransferCarriesRetiredTablesBothWays(t *testing.T) {
	f := retiredFixture(t)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "registered"})

	if unused, err := f.manager.Unused(ctx, "isolated"); err != nil || !unused {
		t.Fatalf("a store without rows is unused: %v %v", unused, err)
	}
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	wantLists, wantItems := []string{"1|first list", "2|<null>"}, []string{"10|1|first item", "11|2|second item"}
	if got := rowsOf(t, isolated, "old_lists", 1, "id", "title"); !slices.Equal(got, wantLists) {
		t.Fatalf("carried lists = %v", got)
	}
	if got := rowsOf(t, isolated, "old_items", 1, "id", "list_id", "body"); !slices.Equal(got, wantItems) {
		t.Fatalf("carried items = %v", got)
	}
	// Only the moved organisation's rows travelled.
	if got := rowsOf(t, isolated, "old_lists", 2, "id"); len(got) != 0 {
		t.Fatalf("another organisation's retired rows were copied: %v", got)
	}
	copies, err := f.manager.RetainedCopies(ctx, "isolated")
	if err != nil || !slices.Equal(copies, []string{"old_items", "old_lists"}) {
		t.Fatalf("data-only copies recorded = %v, %v", copies, err)
	}
	if original, err := f.manager.RetainedCopies(ctx, "shared"); err != nil || len(original) != 0 {
		t.Fatalf("the original store was recorded as a copy: %v %v", original, err)
	}
	// The new tables are valid tenant storage and count as the tenant's data.
	if err := f.manager.Prepare(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if empty, err := f.manager.Empty(ctx, "isolated", 1); err != nil || empty {
		t.Fatalf("retired rows do not count as tenant data: %v %v", empty, err)
	}
	if unused, err := f.manager.Unused(ctx, "isolated"); err != nil || unused {
		t.Fatalf("a store holding only retired rows was reported unused: %v %v", unused, err)
	}
	// A second copy without resume is refused because of the retired rows too.
	run(t, isolated, "DELETE FROM notes WHERE tenant_id = 1")
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err == nil || !strings.Contains(err.Error(), "already contains data") {
		t.Fatalf("retired rows in the target were overwritten: %v", err)
	}
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", true); err != nil {
		t.Fatal(err)
	}

	// Cleanup removes the moved organisation's retired rows from the source,
	// children before parents, and nothing else.
	if err := f.manager.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 0 {
		t.Fatalf("retired rows left behind in the source: %v", got)
	}
	if got := rowsOf(t, shared, "old_items", 2, "id", "list_id", "body"); !slices.Equal(got, []string{"10|1|other item"}) {
		t.Fatalf("another organisation's retired rows changed: %v", got)
	}
	if got := rowsOf(t, shared, "old_lists", 2, "id", "title"); !slices.Equal(got, []string{"1|other organisation"}) {
		t.Fatalf("another organisation's retired rows changed: %v", got)
	}

	// The way back: the shared store still has the original tables.
	if err := f.manager.Copy(ctx, 1, "isolated", "shared", false); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Cleanup(ctx, "isolated", 1); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, shared, "old_lists", 1, "id", "title"); !slices.Equal(got, wantLists) {
		t.Fatalf("returned lists = %v", got)
	}
	if got := rowsOf(t, shared, "old_items", 1, "id", "list_id", "body"); !slices.Equal(got, wantItems) {
		t.Fatalf("returned items = %v", got)
	}
	if empty, err := f.manager.Empty(ctx, "isolated", 1); err != nil || !empty {
		t.Fatalf("cleanup left retired rows in the isolated store: %v %v", empty, err)
	}
	if valueFor(t, f.manager, 1, "shared") != "registered" {
		t.Fatal("registered rows were lost")
	}
}

// An organisation without rows in a retired table does not spread that table
// to stores that never had it.
func TestTransferCreatesNoRetiredTableWithoutRows(t *testing.T) {
	f := retiredFixture(t)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	put(t, f.manager, 3, "shared", "notes", map[string]any{"id": 1, "value": "no retired rows"})
	if err := f.manager.Copy(ctx, 3, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, isolated, "old_lists") || hasTable(t, isolated, "old_items") || hasTable(t, isolated, retainedCopies) {
		t.Fatal("an empty retired table was created in the target")
	}
	if valueFor(t, f.manager, 3, "isolated") != "no retired rows" {
		t.Fatal("registered rows were not copied")
	}
}

// A failed copy leaves no trace: not the rows, not the created tables.
func TestFailedTransferCreatesNoRetiredTables(t *testing.T) {
	global := tenancycontracts.TenantTableDefinition{Name: "global_keys", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"id"}}
	f := retiredFixture(t, global)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	// The data-only copies are created first; a registered table then
	// collides with another organisation's key in the target.
	put(t, f.manager, 1, "shared", "global_keys", map[string]any{"id": 7, "value": "source"})
	put(t, f.manager, 2, "isolated", "global_keys", map[string]any{"id": 7, "value": "protected"})
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err == nil {
		t.Fatal("a colliding transfer committed")
	}
	if hasTable(t, isolated, "old_lists") || hasTable(t, isolated, "old_items") || hasTable(t, isolated, retainedCopies) {
		t.Fatal("a failed transfer left retired tables in the target")
	}
	if got := rowsOf(t, shared, "old_items", 1, "id"); !slices.Equal(got, []string{"10", "11"}) {
		t.Fatalf("a failed transfer changed the source: %v", got)
	}
}

func TestTransferRefusesRetiredTablesWithDifferentColumns(t *testing.T) {
	f := retiredFixture(t)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	retire(t, isolated, "CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,name TEXT,PRIMARY KEY(tenant_id,id))")
	err := f.manager.Copy(ctx, 1, "shared", "isolated", false)
	if err == nil || !strings.Contains(err.Error(), "retained table old_lists") || !strings.Contains(err.Error(), "columns differ") {
		t.Fatalf("drifted retired table was carried: %v", err)
	}
	if got := rowsOf(t, isolated, "old_lists", 1, "id"); len(got) != 0 {
		t.Fatalf("a refused transfer wrote rows: %v", got)
	}
}

// archive is a snapshot held in memory, as Backup holds one in an archive.
func archive(t *testing.T, m *Manager, tenantID uint, connection string) restoreRows {
	t.Helper()
	ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(tenantID)), connection)
	source := restoreRows{data: map[string][]byte{}}
	if err := m.Snapshot(ctx, func(reader tenancycontracts.TenantSnapshotReader) error {
		source.tables = reader.Tables()
		for _, table := range source.tables {
			var out bytes.Buffer
			if _, err := reader.WriteTable(ctx, table.Name, &out); err != nil {
				return err
			}
			source.data[table.Name] = out.Bytes()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return source
}

func tableNames(tables []tenancycontracts.TenantTableDefinition) []string {
	names := make([]string, len(tables))
	for i, table := range tables {
		names[i] = table.Name
		if table.Retired {
			names[i] += " (retired)"
		}
	}
	return names
}

var receiptTable = tenancycontracts.TenantTableDefinition{Name: "restore_receipts", Columns: []string{"tenant_id", "operation_id"}, PrimaryKey: []string{"tenant_id", "operation_id"}}

func TestSnapshotAndRestoreCarryRetiredTables(t *testing.T) {
	f := retiredFixture(t, receiptTable)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	put(t, f.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "registered"})

	// An archive must hold the registered tables; it may hold the retired ones.
	if got, want := tableNames(fixtureSnapshotSchemas(t, f.manager)), []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}; !slices.Equal(got, want) {
		t.Fatalf("restore schemas = %v, want %v", got, want)
	}
	source := archive(t, f.manager, 1, "shared")
	if got, want := tableNames(source.tables), []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}; !slices.Equal(got, want) {
		t.Fatalf("snapshot tables = %v, want %v", got, want)
	}
	if got := source.tables[3]; !slices.Equal(got.Columns, []string{"tenant_id", "id", "list_id", "body"}) || !slices.Equal(got.PrimaryKey, []string{"tenant_id", "id"}) {
		t.Fatalf("snapshot did not describe the retired table as stored: %+v", got)
	}
	if text := string(source.data["old_items"]); !strings.Contains(text, "first item") || strings.Contains(text, "other item") {
		t.Fatalf("retired snapshot rows leaked or were lost: %s", text)
	}
	// A store that never held the tables snapshots without them.
	if got := tableNames(archive(t, f.manager, 9, "isolated").tables); !slices.Equal(got, []string{"notes", "restore_receipts"}) {
		t.Fatalf("snapshot of a store without retired tables = %v", got)
	}

	wantLists, wantItems := []string{"1|first list", "2|<null>"}, []string{"10|1|first item", "11|2|second item"}
	t.Run("into the store that holds the tables", func(t *testing.T) {
		run(t, shared, "INSERT INTO old_lists (tenant_id,id,title) VALUES (3,5,'replaced')")
		target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(3)), "shared")
		if err := f.manager.ImportSnapshot(target, 1, source, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "same-store"}); err != nil {
			t.Fatal(err)
		}
		if got := rowsOf(t, shared, "old_lists", 3, "id", "title"); !slices.Equal(got, wantLists) {
			t.Fatalf("restored lists = %v", got)
		}
		if got := rowsOf(t, shared, "old_items", 3, "id", "list_id", "body"); !slices.Equal(got, wantItems) {
			t.Fatalf("restored items = %v", got)
		}
		// The source and the other organisation keep their rows.
		if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 2 {
			t.Fatalf("restore changed the source organisation: %v", got)
		}
		if got := rowsOf(t, shared, "old_items", 2, "id", "body"); !slices.Equal(got, []string{"10|other item"}) {
			t.Fatalf("restore changed another organisation: %v", got)
		}
		if copies, err := f.manager.RetainedCopies(ctx, "shared"); err != nil || len(copies) != 0 {
			t.Fatalf("existing tables were recorded as copies: %v %v", copies, err)
		}
	})
	t.Run("into a store that lacks the tables", func(t *testing.T) {
		target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(4)), "isolated")
		marker := tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "new-store"}
		// A failed import creates nothing.
		source.fail = true
		if err := f.manager.ImportSnapshot(target, 1, source, marker); err == nil {
			t.Fatal("injected failure succeeded")
		}
		source.fail = false
		if hasTable(t, isolated, "old_lists") || hasTable(t, isolated, retainedCopies) {
			t.Fatal("a failed restore left retired tables in the target")
		}
		if err := f.manager.ImportSnapshot(target, 1, source, marker); err != nil {
			t.Fatal(err)
		}
		if got := rowsOf(t, isolated, "old_lists", 4, "id", "title"); !slices.Equal(got, wantLists) {
			t.Fatalf("restored lists = %v", got)
		}
		if got := rowsOf(t, isolated, "old_items", 4, "id", "list_id", "body"); !slices.Equal(got, wantItems) {
			t.Fatalf("restored items = %v", got)
		}
		if copies, err := f.manager.RetainedCopies(ctx, "isolated"); err != nil || !slices.Equal(copies, []string{"old_items", "old_lists"}) {
			t.Fatalf("data-only copies recorded = %v, %v", copies, err)
		}
		if err := f.manager.Prepare(ctx, "isolated"); err != nil {
			t.Fatal(err)
		}
		// The restored organisation snapshots again with the same rows.
		again := archive(t, f.manager, 4, "isolated")
		if got := tableNames(again.tables); !slices.Equal(got, []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}) {
			t.Fatalf("second snapshot tables = %v", got)
		}
		if strings.Count(string(again.data["old_items"]), "\n") != 2 {
			t.Fatalf("second snapshot rows = %s", again.data["old_items"])
		}
	})
	// An archive taken where the module left nothing replaces everything the
	// target holds for the organisation, retired rows included.
	t.Run("an archive without the tables clears them", func(t *testing.T) {
		empty := archive(t, f.manager, 9, "isolated")
		// Its store gained the copies above; describe it as it was archived.
		empty.tables = empty.tables[:2]
		target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(3)), "shared")
		if err := f.manager.ImportSnapshot(target, 9, empty, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "clear"}); err != nil {
			t.Fatal(err)
		}
		if got := rowsOf(t, shared, "old_items", 3, "id"); len(got) != 0 {
			t.Fatalf("retired rows survived a restore that replaces the organisation: %v", got)
		}
		if got := rowsOf(t, shared, "old_items", 2, "id"); len(got) != 1 {
			t.Fatalf("another organisation's rows were deleted: %v", got)
		}
	})
}

func TestRestoreRefusesUnknownAndMalformedRetiredTables(t *testing.T) {
	f := retiredFixture(t, receiptTable)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	seedRetired(t, shared)
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(3)), "isolated")
	marker := func(id string) tenancycontracts.TenantRestoreMarker {
		return tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: id}
	}
	cases := map[string]struct {
		change func(*restoreRows)
		want   string
	}{
		"table that is neither registered nor retired": {func(s *restoreRows) {
			s.tables = append(s.tables, tenancycontracts.TenantTableDefinition{Name: "stray_rows", Columns: []string{"tenant_id", "id"}, PrimaryKey: []string{"tenant_id", "id"}})
		}, "table set mismatch"},
		"missing registered table":   {func(s *restoreRows) { s.tables = s.tables[1:] }, "restore schema"},
		"retired table listed twice": {func(s *restoreRows) { s.tables = append(s.tables, s.tables[2]) }, "repeats old_lists"},
		"retired table without tenant_id": {func(s *restoreRows) {
			s.tables[2].Columns = []string{"id", "title"}
			s.tables[2].PrimaryKey = []string{"id"}
		}, "no tenant_id"},
		"retired table without a key": {func(s *restoreRows) { s.tables[2].PrimaryKey = nil }, "no primary key"},
		"retired column that is not an identifier": {func(s *restoreRows) {
			s.tables[2].Columns = []string{"tenant_id", "id", `title") ; DROP TABLE notes; --`}
		}, "invalid or repeated column"},
		"another organisation's retired row": {func(s *restoreRows) {
			s.data["old_lists"] = bytes.Replace(s.data["old_lists"], []byte(`{"kind":"int","data":"1"},{"kind":"int","data":"2"}`), []byte(`{"kind":"int","data":"2"},{"kind":"int","data":"2"}`), 1)
		}, "another tenant discriminator"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			source := archive(t, f.manager, 1, "shared")
			test.change(&source)
			err := f.manager.ImportSnapshot(target, 1, source, marker(fmt.Sprintf("refused-%d", len(name))))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want it to contain %q", err, test.want)
			}
			if hasTable(t, scoped(t, f.manager, "isolated"), "old_lists") {
				t.Fatal("a refused restore created a retired table")
			}
		})
	}
}

// HasTable lets the fixture schema answer Manager.Unused. Like Goravel's
// PostgreSQL schema, an unqualified name is looked up in every schema; the
// manager's schemaScoped wrapper qualifies it.
func (s *testSchema) HasTable(name string) bool {
	c := connection{pool: s.orm.pool, config: s.orm.configuration}
	if schema, table, qualified := strings.Cut(name, "."); qualified {
		c.config.Schema, name = schema, table
	}
	present, err := c.hasTableOn(context.Background(), c.pool, name)
	return err == nil && present
}

// Review F2/F11: a backup taken before module:purge lists the module's
// tables. Once they are recorded as purged, restore accepts the archive,
// restores everything else and leaves the purged rows out.
func TestRestoreAcceptsAnArchiveWithPurgedTablesAndSkipsThem(t *testing.T) {
	before := retiredFixture(t, receiptTable)
	seedRetired(t, scoped(t, before.manager, "shared"))
	put(t, before.manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "kept"})
	source := archive(t, before.manager, 1, "shared")

	// The product after the purge and a rebuild: no retired record.
	after := newFixture(t, receiptTable)
	ctx := context.Background()
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "shared")
	marker := tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "pre-purge"}
	if err := after.manager.ImportSnapshot(target, 1, source, marker); err == nil || !strings.Contains(err.Error(), "table set mismatch") {
		t.Fatalf("an archive with unknown tables was accepted: %v", err)
	}
	if err := after.manager.DeclarePurged("old_lists", "old_items"); err != nil {
		t.Fatal(err)
	}
	if got, want := tableNames(fixtureSnapshotSchemas(t, after.manager)), []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}; !slices.Equal(got, want) {
		t.Fatalf("restore schemas = %v, want %v", got, want)
	}
	if err := after.manager.ImportSnapshot(target, 1, source, marker); err != nil {
		t.Fatal(err)
	}
	shared := scoped(t, after.manager, "shared")
	if valueFor(t, after.manager, 1, "shared") != "kept" {
		t.Fatal("the registered rows were not restored")
	}
	if hasTable(t, shared, "old_lists") || hasTable(t, shared, "old_items") || hasTable(t, shared, retainedCopies) {
		t.Fatal("purged tables came back with the restore")
	}
	// A purged table that reappears in a store is still unregistered data.
	retire(t, shared, retiredParents)
	if err := after.manager.Prepare(ctx, "shared"); err == nil || !strings.Contains(err.Error(), "missing from the migration registry") {
		t.Fatalf("a purged table present in a store was accepted: %v", err)
	}
	for name, table := range map[string]string{"registered": "notes", "declared twice": "old_lists", "reserved": "core_scoped_migrations"} {
		if err := after.manager.DeclarePurged(table); err == nil {
			t.Errorf("%s table %q was declared purged", name, table)
		}
	}
}

func sqliteTypes(t *testing.T, c connection, table string) []string {
	t.Helper()
	columns, err := c.opaqueColumnsOn(context.Background(), c.pool, table)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = column.name + ":" + strings.ToLower(column.kind)
	}
	return out
}

// Review F1 on SQLite: the copy takes the source's declared types, not the
// types of the first organisation's values.
func TestRetainedCopyTypesDoNotDependOnTheFirstOrganisation(t *testing.T) {
	f := retiredFixture(t, receiptTable)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	seedRetired(t, shared)
	run(t, shared, "ALTER TABLE old_lists ADD COLUMN weight INTEGER")
	run(t, shared, "UPDATE old_lists SET weight = 40 WHERE tenant_id = 1")
	run(t, shared, "INSERT INTO old_lists (tenant_id,id,title,weight) VALUES (7,1,NULL,NULL)")
	empty, full := archive(t, f.manager, 7, "shared"), archive(t, f.manager, 1, "shared")
	if got := empty.tables[2]; got.Engine != "SQLite" || len(got.ColumnTypes) != 4 || got.ColumnTypes[3].Type != "integer" {
		t.Fatalf("the snapshot did not record the stored column types: %+v", got)
	}
	marker := func(id string) tenancycontracts.TenantRestoreMarker {
		return tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: id}
	}
	scope := func(tenant uint, connection string) context.Context {
		return tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant)), connection)
	}
	if err := f.manager.ImportSnapshot(scope(7, "isolated"), 7, empty, marker("nulls-first")); err != nil {
		t.Fatal(err)
	}
	if got, want := sqliteTypes(t, isolated, "old_lists"), sqliteTypes(t, shared, "old_lists"); !slices.Equal(got, want) {
		t.Fatalf("copy columns after a null-only organisation = %v, source has %v", got, want)
	}
	if err := f.manager.ImportSnapshot(scope(8, "isolated"), 1, full, marker("values-second")); err != nil {
		t.Fatal(err)
	}
	// The integer stayed an integer: it was not stored as text.
	if got := rowsOf(t, isolated, "old_lists", 8, "id", "typeof(weight)", "weight"); !slices.Equal(got, []string{"1|integer|40", "2|integer|40"}) {
		t.Fatalf("restored values = %v", got)
	}
	if err := f.manager.Copy(ctx, 2, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}

	// The fallback for an archive without recorded types leaves a null-only
	// column untyped instead of calling it text.
	bare := archive(t, f.manager, 7, "shared")
	for i := range bare.tables {
		bare.tables[i].Engine, bare.tables[i].ColumnTypes = "", nil
	}
	fallback := retiredFixture(t, receiptTable)
	if err := fallback.manager.ImportSnapshot(scope(7, "isolated"), 7, bare, marker("fallback")); err != nil {
		t.Fatal(err)
	}
	if got := sqliteTypes(t, scoped(t, fallback.manager, "isolated"), "old_lists"); !slices.Equal(got, []string{"tenant_id:integer", "id:integer", "title:", "weight:"}) {
		t.Fatalf("fallback copy columns = %v", got)
	}
}

// Review F4: retired modules are recorded by key, so a table may be declared
// before the retired table it references. The carry orders by dependency.
func TestRetiredTablesAreCarriedParentsFirstWhateverTheDeclaredOrder(t *testing.T) {
	f := newFixture(t, receiptTable)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	retire(t, shared, retiredParents, retiredChildren)
	// The child's module sorts first.
	if err := f.manager.DeclareRetired("old_items", "old_lists"); err != nil {
		t.Fatal(err)
	}
	seedRetired(t, shared)
	// Both stores hold the original tables, foreign key included.
	retire(t, isolated, retiredParents, retiredChildren)
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if got := rowsOf(t, isolated, "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("carried items = %v", got)
	}
	source := archive(t, f.manager, 1, "shared")
	if got := tableNames(source.tables); !slices.Equal(got, []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}) {
		t.Fatalf("snapshot order = %v", got)
	}
	if err := f.manager.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "shared")
	if err := f.manager.ImportSnapshot(target, 1, source, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "order"}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("restored items = %v", got)
	}
}

// cycleScenario: the retired tables reference each other. Nothing that only
// reads may fail, and rows are carried as while the module was installed.
func cycleScenario(t *testing.T, m *Manager, ctx context.Context) {
	t.Helper()
	source := archive(t, m, 1, "shared")
	if got := tableNames(source.tables); !slices.Equal(got, []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}) {
		t.Fatalf("snapshot tables = %v", got)
	}
	if empty, err := m.Empty(ctx, "shared", 1); err != nil || empty {
		t.Fatalf("Empty = %v, %v", empty, err)
	}
	if unused, err := m.Unused(ctx, "shared"); err != nil || unused {
		t.Fatalf("Unused = %v, %v", unused, err)
	}
	if err := m.Prepare(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if err := m.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if err := m.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "shared")
	if err := m.ImportSnapshot(target, 1, source, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "cycle"}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := rowsOf(t, scoped(t, m, "shared"), "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("restored items = %v", got)
	}
	if got := rowsOf(t, scoped(t, m, "shared"), "old_lists", 1, "id", "default_item"); !slices.Equal(got, []string{"1|10", "2|<null>"}) {
		t.Fatalf("restored back-references = %v", got)
	}
	if got := rowsOf(t, scoped(t, m, "isolated"), "old_lists", 1, "id", "default_item"); !slices.Equal(got, []string{"1|10", "2|<null>"}) {
		t.Fatalf("copied back-references = %v", got)
	}
}

// Recheck 2: a foreign-key cycle among retired tables must not break
// snapshots, emptiness checks, moves, cleanup or restores.
func TestRetiredTablesInAForeignKeyCycleAreStillCarried(t *testing.T) {
	f := newFixture(t, receiptTable)
	shared := scoped(t, f.manager, "shared")
	retire(t, shared,
		"CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,title TEXT,default_item INTEGER,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,default_item) REFERENCES old_items(tenant_id,id))",
		retiredChildren)
	if err := f.manager.DeclareRetired("old_lists", "old_items"); err != nil {
		t.Fatal(err)
	}
	seedRetired(t, shared)
	// The back-references hold values, so parents-first has no answer and
	// the deferred foreign-key check is what lets the rows travel.
	run(t, shared, "UPDATE old_lists SET default_item = 10 WHERE id = 1")
	// The isolated store holds the same real tables.
	retire(t, scoped(t, f.manager, "isolated"),
		"CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,title TEXT,default_item INTEGER,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,default_item) REFERENCES old_items(tenant_id,id))",
		retiredChildren)
	cycleScenario(t, f.manager, context.Background())
}

// Recheck 1: a copy whose types were guessed must not trap organisations.
// SQLite does not enforce declared types, so nothing is refused there.
func TestGuessedCopyDoesNotBlockMovesOrRestores(t *testing.T) {
	f := retiredFixture(t, receiptTable)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	seedRetired(t, shared)
	run(t, shared, "INSERT INTO old_lists (tenant_id,id,title) VALUES (7,1,NULL)")
	put(t, f.manager, 3, "shared", "notes", map[string]any{"id": 1, "value": "no retired rows"})
	bare := archive(t, f.manager, 7, "shared")
	for i := range bare.tables {
		bare.tables[i].Engine, bare.tables[i].ColumnTypes = "", nil
	}
	scope := func(tenant uint, connection string) context.Context {
		return tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant)), connection)
	}
	marker := func(id string) tenancycontracts.TenantRestoreMarker {
		return tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: id}
	}
	if err := f.manager.ImportSnapshot(scope(7, "isolated"), 7, bare, marker("guessed")); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Copy(ctx, 3, "shared", "isolated", false); err != nil {
		t.Fatalf("an organisation without retired rows was refused: %v", err)
	}
	if err := f.manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatalf("a move into the store with the guessed copy was refused: %v", err)
	}
	if err := f.manager.ImportSnapshot(scope(2, "isolated"), 2, archive(t, f.manager, 2, "shared"), marker("typed")); err != nil {
		t.Fatalf("a typed restore into the guessed copy was refused: %v", err)
	}
	if err := f.manager.Cleanup(ctx, "shared", 7); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Copy(ctx, 7, "isolated", "shared", false); err != nil {
		t.Fatalf("a move out of the store with the guessed copy was refused: %v", err)
	}
	if got := rowsOf(t, scoped(t, f.manager, "isolated"), "old_lists", 1, "id", "title"); !slices.Equal(got, []string{"1|first list", "2|<null>"}) {
		t.Fatalf("carried lists = %v", got)
	}
}

// Recheck 6: a column type reaches CREATE TABLE only in a closed shape.
func TestOpaqueTypeGrammar(t *testing.T) {
	for _, kind := range []string{"", "bigint", "INTEGER", "character varying(255)", "varchar(80)", "numeric(10,2)", "timestamp(0) without time zone",
		"timestamp with time zone", "double precision", "text[]", "jsonb", "tinyint(1)", "unsigned big int", "datetime"} {
		if !validOpaqueType(kind) {
			t.Errorf("refused %q", kind)
		}
	}
	for _, kind := range []string{"bigint REFERENCES users (id)", "bigint references users", "bigint CHECK (txid_current() > 0)", "text, extra text",
		"bigint GENERATED ALWAYS AS (1) STORED", "text DEFAULT 1", "text collate c", `"char"`, "text) ; DROP TABLE notes; --", "numeric(10,2,3)",
		"bigint not null", "text primary key", "int unique", "a b c d e", "1abc", "text()", "varchar(255)(1)"} {
		if validOpaqueType(kind) {
			t.Errorf("accepted %q", kind)
		}
	}
}

func TestWidensAcceptsOnlyValuePreservingColumnChanges(t *testing.T) {
	for _, pair := range [][2]string{
		{"smallint", "integer"}, {"integer", "bigint"}, {"bigint", "bigint"},
		{"integer", "numeric"}, {"integer", "numeric(10)"}, {"bigint", "numeric(20,0)"},
		{"numeric(10,2)", "numeric(12,2)"}, {"numeric(10,2)", "numeric"}, {"numeric(10)", "numeric(12,0)"},
		{"timestamp(0) without time zone", "timestamp without time zone"}, {"timestamp(0) with time zone", "timestamp(3) with time zone"},
		{"text", "character varying"}, {"text", "character varying(80)"}, {"character varying(80)", "text"},
		{"character varying(80)", "character varying(40)"}, {"character varying", "character varying(10)"}, {"character(3)", "text"},
	} {
		if !widens(pair[0], pair[1]) {
			t.Errorf("%s into %s was refused", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"bigint", "integer"}, {"integer", "smallint"}, {"integer", "numeric(5)"}, {"integer", "numeric(12,2)"}, {"bigint", "text"},
		{"numeric(10,2)", "numeric(10,0)"}, {"numeric(10,2)", "numeric(10,4)"}, {"numeric(10,2)", "numeric(9,2)"}, {"numeric", "numeric(10,2)"}, {"numeric(10,2)", "bigint"},
		{"timestamp with time zone", "timestamp without time zone"}, {"timestamp without time zone", "timestamp with time zone"},
		{"timestamp without time zone", "timestamp(0) without time zone"}, {"timestamp(3) with time zone", "timestamp(0) with time zone"},
		{"text", "bytea"}, {"jsonb", "text"}, {"real", "double precision"}, {"boolean", "integer"}, {"text", "character(3)"},
	} {
		if widens(pair[0], pair[1]) {
			t.Errorf("%s into %s was accepted", pair[0], pair[1])
		}
	}
}

// SQLite converts by column affinity: the text '007' put into an INTEGER
// column is stored as 7. No type check sees that; the read-back comparison
// of a restored retired table does, and the restore is refused.
func TestRestoreIntoARetiredTableIsVerifiedByReadingBack(t *testing.T) {
	f := retiredFixture(t, receiptTable)
	ctx := context.Background()
	shared, isolated := scoped(t, f.manager, "shared"), scoped(t, f.manager, "isolated")
	run(t, shared, "INSERT INTO old_lists (tenant_id,id,title) VALUES (1,1,'007'),(1,2,'plain')")
	source := archive(t, f.manager, 1, "shared")
	// The target holds the real table with another declaration.
	retire(t, isolated, "CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,title INTEGER,PRIMARY KEY(tenant_id,id))")
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "isolated")
	err := f.manager.ImportSnapshot(target, 1, source, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "affinity"})
	if err == nil || !strings.Contains(err.Error(), "restore verification failed for retained table old_lists") {
		t.Fatalf("a value changed by column affinity was restored silently: %v", err)
	}
	if got := rowsOf(t, isolated, "old_lists", 1, "id"); len(got) != 0 {
		t.Fatalf("a refused restore wrote rows: %v", got)
	}
	// With a declaration that keeps the values, the same archive restores.
	run(t, isolated, "DROP TABLE old_lists")
	retire(t, isolated, "CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,title VARCHAR(40),PRIMARY KEY(tenant_id,id))")
	if err := f.manager.ImportSnapshot(target, 1, source, tenancycontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "kept"}); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, isolated, "old_lists", 1, "id", "title"); !slices.Equal(got, []string{"1|007", "2|plain"}) {
		t.Fatalf("restored lists = %v", got)
	}
}
