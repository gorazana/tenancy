package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/schema"
	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// postgresRetiredFixture uses one schema per store on a disposable cluster
// (TENANCY_TEST_POSTGRES_DSN) and drops the schemas on completion. The shared
// store holds a removed module's tables; "isolated" and "fresh" never did.
func postgresRetiredFixture(t *testing.T) (*Manager, map[string]connection, context.Context) {
	t.Helper()
	dsn := os.Getenv("TENANCY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL DSN not supplied")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	if err := pool.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	prefix := "retired_" + strings.ToLower(rand.Text())
	orms := map[string]*testORM{}
	stores := map[string]connection{}
	cfg := &testConfig{values: map[string]any{"database.default": "landlord", "tenancy.shared_connection": "shared"}}
	for _, name := range []string{"landlord", "shared", "isolated", "fresh"} {
		namespace := prefix + "_" + name
		if _, err := pool.ExecContext(ctx, "CREATE SCHEMA "+quote(namespace)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.ExecContext(context.Background(), "DROP SCHEMA "+quote(namespace)+" CASCADE") })
		orms[name] = &testORM{pool: pool, configuration: database.Config{Driver: "PostgreSQL", Database: "postgres", Schema: namespace}, connections: orms}
		cfg.values["database.connections."+name] = true
		cfg.values["database.connections."+name+".schema"] = namespace
		stores[name] = connection{pool: pool, config: orms[name].configuration}
	}
	tables := []corecontracts.TenantTableDefinition{
		{Name: "notes", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"tenant_id", "id"}},
		receiptTable,
	}
	migration := corecontracts.TenantMigration{Signature: "postgres_retired_fixture", Tables: tables, Up: func(ctx context.Context, s schema.Schema) error {
		c := connection{pool: pool, config: s.Orm().Config()}
		for _, query := range []string{
			"CREATE TABLE IF NOT EXISTS " + c.table("notes") + " (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))",
			"CREATE TABLE IF NOT EXISTS " + c.table("restore_receipts") + " (tenant_id BIGINT NOT NULL,operation_id TEXT NOT NULL,PRIMARY KEY(tenant_id,operation_id))",
		} {
			if _, err := pool.ExecContext(ctx, query); err != nil {
				return err
			}
		}
		return nil
	}}
	root := orms["landlord"]
	manager, err := NewManager(root, &testSchema{orm: root}, cfg, []corecontracts.TenantMigration{migration})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "isolated", "fresh"} {
		if err := manager.Migrate(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	// The removed module's own schema: a serial key, typed columns, a
	// secondary index and a tenant-owned foreign key.
	shared := stores["shared"]
	retire(t, shared,
		"CREATE TABLE "+shared.table("old_lists")+" (tenant_id BIGINT NOT NULL,id BIGSERIAL,title VARCHAR(80),amount NUMERIC(10,2),active BOOLEAN NOT NULL DEFAULT true,made_at TIMESTAMPTZ,payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
		"CREATE INDEX old_lists_title ON "+shared.table("old_lists")+" (tenant_id,title)",
		"CREATE TABLE "+shared.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,list_id) REFERENCES "+shared.table("old_lists")+"(tenant_id,id))",
	)
	if err := manager.DeclareRetired("old_lists", "old_items"); err != nil {
		t.Fatal(err)
	}
	run(t, shared, "INSERT INTO "+shared.table("old_lists")+" (tenant_id,id,title,amount,active,made_at,payload,digest) VALUES "+
		"(1,1,'first list',12.50,true,'2026-03-04T05:06:07Z','{\"k\": [1, 2]}','\\x00ff10'),(1,2,NULL,NULL,false,NULL,NULL,NULL),(2,1,'other organisation',1.00,true,NULL,NULL,NULL)")
	run(t, shared, "INSERT INTO "+shared.table("old_items")+" (tenant_id,id,list_id,body) VALUES (1,10,1,'first item'),(1,11,2,'second item'),(2,10,1,'other item')")
	return manager, stores, ctx
}

// listColumns renders every typed column as text so the same rows can be
// compared across the original table and a data-only copy.
var listColumns = []string{"id", "title", "amount::text", "active::text", "to_char(made_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS')", "payload::text", "encode(digest,'hex')"}

var wantPostgresLists = []string{`1|first list|12.50|true|2026-03-04 05:06:07|{"k": [1, 2]}|00ff10`, `2|<null>|<null>|false|<null>|<null>|<null>`}
var wantPostgresItems = []string{"10|1|first item", "11|2|second item"}

func columnTypes(t *testing.T, c connection, name string) []string {
	t.Helper()
	columns, err := c.opaqueColumnsOn(context.Background(), c.pool, name)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = column.name + " " + column.kind
		if column.notNull {
			out[i] += " not null"
		}
	}
	return out
}

func TestPostgreSQLTransferCarriesRetiredTables(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	shared, isolated := stores["shared"], stores["isolated"]
	put(t, manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "registered"})
	// The registry check accepts the store that holds the tables and the
	// stores that never did (RS2-3.1 on PostgreSQL).
	for _, name := range []string{"shared", "isolated"} {
		if err := manager.Migrate(ctx, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, isolated, "old_lists", 1, listColumns...); !slices.Equal(got, wantPostgresLists) {
		t.Fatalf("carried lists = %q", got)
	}
	if got := rowsOf(t, isolated, "old_items", 1, "id", "list_id", "body"); !slices.Equal(got, wantPostgresItems) {
		t.Fatalf("carried items = %q", got)
	}
	if got := rowsOf(t, isolated, "old_lists", 2, "id"); len(got) != 0 {
		t.Fatalf("another organisation's retired rows were copied: %v", got)
	}
	// The copy keeps the exact column types, nullability and key.
	want := []string{"tenant_id bigint not null", "id bigint not null", "title character varying(80)", "amount numeric(10,2)", "active boolean not null", "made_at timestamp with time zone", "payload jsonb", "digest bytea"}
	if got := columnTypes(t, isolated, "old_lists"); !slices.Equal(got, want) {
		t.Fatalf("data-only copy columns = %q", got)
	}
	if keys, err := isolated.primaryKeys(ctx, "old_lists"); err != nil || !slices.Equal(keys, []string{"tenant_id", "id"}) {
		t.Fatalf("data-only copy key = %v %v", keys, err)
	}
	copies, err := manager.RetainedCopies(ctx, "isolated")
	if err != nil || !slices.Equal(copies, []string{"old_items", "old_lists"}) {
		t.Fatalf("data-only copies recorded = %v, %v", copies, err)
	}
	if err := manager.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if unused, err := manager.Unused(ctx, "isolated"); err != nil || unused {
		t.Fatalf("a store holding retired rows was reported unused: %v %v", unused, err)
	}
	if err := manager.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 0 {
		t.Fatalf("retired rows left behind in the source: %v", got)
	}
	if got := rowsOf(t, shared, "old_items", 2, "id", "list_id", "body"); !slices.Equal(got, []string{"10|1|other item"}) {
		t.Fatalf("another organisation's retired rows changed: %v", got)
	}
	// The way back into the original tables, then the serial key still advances
	// past the returned rows.
	if err := manager.Copy(ctx, 1, "isolated", "shared", false); err != nil {
		t.Fatal(err)
	}
	if err := manager.Cleanup(ctx, "isolated", 1); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, shared, "old_lists", 1, listColumns...); !slices.Equal(got, wantPostgresLists) {
		t.Fatalf("returned lists = %q", got)
	}
	if got := rowsOf(t, shared, "old_items", 1, "id", "list_id", "body"); !slices.Equal(got, wantPostgresItems) {
		t.Fatalf("returned items = %q", got)
	}
	if empty, err := manager.Empty(ctx, "isolated", 1); err != nil || !empty {
		t.Fatalf("cleanup left retired rows in the isolated store: %v %v", empty, err)
	}
	var next int64
	if err := shared.pool.QueryRowContext(ctx, "INSERT INTO "+shared.table("old_lists")+" (tenant_id,title) VALUES (5,'automatic') RETURNING id").Scan(&next); err != nil || next <= 2 {
		t.Fatalf("the original serial key was not repaired: %d %v", next, err)
	}
}

func TestPostgreSQLFailedTransferCreatesNoRetiredTables(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	isolated := stores["isolated"]
	// The same key already belongs to the organisation in the target, so the
	// registered table fails after the data-only copies were created.
	put(t, manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "source"})
	run(t, isolated, "ALTER TABLE "+isolated.table("notes")+" ADD CONSTRAINT notes_value_check CHECK (value <> 'source')")
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err == nil {
		t.Fatal("a refused transfer committed")
	}
	if hasTable(t, isolated, "old_lists") || hasTable(t, isolated, "old_items") || hasTable(t, isolated, retainedCopies) {
		t.Fatal("a failed transfer left retired tables in the target")
	}
	if got := rowsOf(t, stores["shared"], "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("a failed transfer changed the source: %v", got)
	}
}

func TestPostgreSQLSnapshotAndRestoreCarryRetiredTables(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	shared, fresh := stores["shared"], stores["fresh"]
	put(t, manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "registered"})
	source := archive(t, manager, 1, "shared")
	if got, want := tableNames(source.tables), []string{"notes", "restore_receipts", "old_lists (retired)", "old_items (retired)"}; !slices.Equal(got, want) {
		t.Fatalf("snapshot tables = %v, want %v", got, want)
	}
	if text := string(source.data["old_items"]); !strings.Contains(text, "first item") || strings.Contains(text, "other item") {
		t.Fatalf("retired snapshot rows leaked or were lost: %s", text)
	}
	t.Run("into the store that holds the tables", func(t *testing.T) {
		run(t, shared, "INSERT INTO "+shared.table("old_lists")+" (tenant_id,id,title) VALUES (3,5,'replaced')")
		target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(3)), "shared")
		if err := manager.ImportSnapshot(target, 1, source, corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "same-store"}); err != nil {
			t.Fatal(err)
		}
		if got := rowsOf(t, shared, "old_lists", 3, listColumns...); !slices.Equal(got, wantPostgresLists) {
			t.Fatalf("restored lists = %q", got)
		}
		if got := rowsOf(t, shared, "old_items", 3, "id", "list_id", "body"); !slices.Equal(got, wantPostgresItems) {
			t.Fatalf("restored items = %q", got)
		}
		if got := rowsOf(t, shared, "old_items", 2, "id", "body"); !slices.Equal(got, []string{"10|other item"}) {
			t.Fatalf("restore changed another organisation: %v", got)
		}
		if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 2 {
			t.Fatalf("restore changed the source organisation: %v", got)
		}
	})
	t.Run("into a store that lacks the tables", func(t *testing.T) {
		target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(4)), "fresh")
		marker := corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "new-store"}
		source.fail = true
		if err := manager.ImportSnapshot(target, 1, source, marker); err == nil {
			t.Fatal("injected failure succeeded")
		}
		source.fail = false
		if hasTable(t, fresh, "old_lists") || hasTable(t, fresh, retainedCopies) {
			t.Fatal("a failed restore left retired tables in the target")
		}
		if err := manager.ImportSnapshot(target, 1, source, marker); err != nil {
			t.Fatal(err)
		}
		// The archive recorded the stored column types, so the copy has the
		// source's types and every value keeps its own.
		if got := rowsOf(t, fresh, "old_lists", 4, listColumns...); !slices.Equal(got, wantPostgresLists) {
			t.Fatalf("restored lists = %q", got)
		}
		if got := rowsOf(t, fresh, "old_items", 4, "id", "list_id", "body"); !slices.Equal(got, wantPostgresItems) {
			t.Fatalf("restored items = %q", got)
		}
		want := []string{"tenant_id bigint not null", "id bigint not null", "title character varying(80)", "amount numeric(10,2)", "active boolean not null", "made_at timestamp with time zone", "payload jsonb", "digest bytea"}
		if got := columnTypes(t, fresh, "old_lists"); !slices.Equal(got, want) {
			t.Fatalf("restored copy columns = %q", got)
		}
		if copies, err := manager.RetainedCopies(ctx, "fresh"); err != nil || !slices.Equal(copies, []string{"old_items", "old_lists"}) {
			t.Fatalf("data-only copies recorded = %v, %v", copies, err)
		}
		if err := manager.Migrate(ctx, "fresh"); err != nil {
			t.Fatal(err)
		}
		again := archive(t, manager, 4, "fresh")
		if strings.Count(string(again.data["old_lists"]), "\n") != 2 || strings.Count(string(again.data["old_items"]), "\n") != 2 {
			t.Fatalf("second snapshot lost retired rows: %s", again.data["old_lists"])
		}
		// A restored copy moves on like any other retired table.
		if err := manager.Copy(ctx, 4, "fresh", "isolated", false); err != nil {
			t.Fatal(err)
		}
		if got := rowsOf(t, stores["isolated"], "old_items", 4, "id", "list_id", "body"); !slices.Equal(got, wantPostgresItems) {
			t.Fatalf("moved items = %q", got)
		}
	})
}

// Review F1: a data-only copy must not take its column types from the first
// organisation restored into a store. That organisation's columns here hold
// only nulls; the next ones hold real values and arrive by restore and by
// transfer.
func TestPostgreSQLRetainedCopyTypesDoNotDependOnTheFirstOrganisation(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	shared, fresh := stores["shared"], stores["fresh"]
	run(t, shared, "INSERT INTO "+shared.table("old_lists")+" (tenant_id,id,active) VALUES (7,1,false)")
	empty, full := archive(t, manager, 7, "shared"), archive(t, manager, 1, "shared")
	if got := empty.tables[2]; got.Engine != "PostgreSQL" || len(got.ColumnTypes) != 8 || got.ColumnTypes[3].Type != "numeric(10,2)" {
		t.Fatalf("the snapshot did not record the stored column types: %+v", got)
	}
	marker := func(id string) corecontracts.TenantRestoreMarker {
		return corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: id}
	}
	scope := func(tenant uint) context.Context {
		return tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant)), "fresh")
	}
	if err := manager.ImportSnapshot(scope(7), 7, empty, marker("nulls-first")); err != nil {
		t.Fatal(err)
	}
	want := []string{"tenant_id bigint not null", "id bigint not null", "title character varying(80)", "amount numeric(10,2)", "active boolean not null", "made_at timestamp with time zone", "payload jsonb", "digest bytea"}
	if got := columnTypes(t, fresh, "old_lists"); !slices.Equal(got, want) {
		t.Fatalf("copy columns after a null-only organisation = %q", got)
	}
	if err := manager.ImportSnapshot(scope(8), 1, full, marker("values-second")); err != nil {
		t.Fatalf("an organisation with real values could not follow a null-only one: %v", err)
	}
	if got := rowsOf(t, fresh, "old_lists", 8, listColumns...); !slices.Equal(got, wantPostgresLists) {
		t.Fatalf("restored lists = %q", got)
	}
	if err := manager.Copy(ctx, 2, "shared", "fresh", false); err != nil {
		t.Fatalf("a transfer could not follow a null-only organisation: %v", err)
	}
	if got := rowsOf(t, fresh, "old_lists", 2, "id", "title", "amount::text"); !slices.Equal(got, []string{"1|other organisation|1.00"}) {
		t.Fatalf("transferred lists = %q", got)
	}

	// An archive without recorded types (taken while the module was
	// installed) falls back to its values, so that copy's types are guessed.
	// It stays compatible: organisations whose values fit move in and out,
	// and one without rows in the table is never refused.
	bare := archive(t, manager, 7, "shared")
	for i := range bare.tables {
		bare.tables[i].Engine, bare.tables[i].ColumnTypes = "", nil
	}
	isolated := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(7)), "isolated")
	if err := manager.ImportSnapshot(isolated, 7, bare, marker("fallback")); err != nil {
		t.Fatal(err)
	}
	put(t, manager, 3, "shared", "notes", map[string]any{"id": 1, "value": "no retired rows"})
	if err := manager.Copy(ctx, 3, "shared", "isolated", false); err != nil {
		t.Fatalf("an organisation without retired rows was refused: %v", err)
	}
	if err := manager.Copy(ctx, 2, "shared", "isolated", false); err != nil {
		t.Fatalf("an organisation whose values fit the guessed columns was refused: %v", err)
	}
	if got := rowsOf(t, stores["isolated"], "old_lists", 2, "id", "title", "amount"); !slices.Equal(got, []string{"1|other organisation|1.00"}) {
		t.Fatalf("values in the guessed copy = %q", got)
	}
	// And out again, into the real table.
	if err := manager.Cleanup(ctx, "shared", 2); err != nil {
		t.Fatal(err)
	}
	if err := manager.Copy(ctx, 2, "isolated", "shared", false); err != nil {
		t.Fatalf("an organisation could not leave the store with the guessed copy: %v", err)
	}
	if got := rowsOf(t, shared, "old_lists", 2, "id", "title", "amount::text"); !slices.Equal(got, []string{"1|other organisation|1.00"}) {
		t.Fatalf("values back in the real table = %q", got)
	}
	// Values that do not fit are refused by the engine, and nothing is written.
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err == nil || !strings.Contains(err.Error(), "old_lists") {
		t.Fatalf("binary values were written into a text column: %v", err)
	}
	if got := rowsOf(t, stores["isolated"], "old_lists", 1, "id"); len(got) != 0 {
		t.Fatalf("a refused carry wrote rows: %v", got)
	}
}

// Two real tables whose column differs in kind are a genuine conflict. It is
// refused by column name, and only for an organisation that has rows there.
func TestPostgreSQLCarryRefusesOnlyAGenuineTypeConflict(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	fresh := stores["fresh"]
	retire(t, fresh,
		"CREATE TABLE "+fresh.table("old_lists")+" (tenant_id BIGINT NOT NULL,id INTEGER NOT NULL,title TEXT,amount NUMERIC(10,2),active BOOLEAN NOT NULL DEFAULT true,made_at TIMESTAMPTZ,payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
		"CREATE TABLE "+fresh.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body BYTEA,PRIMARY KEY(tenant_id,id))")
	put(t, manager, 3, "shared", "notes", map[string]any{"id": 1, "value": "no retired rows"})
	if err := manager.Copy(ctx, 3, "shared", "fresh", false); err != nil {
		t.Fatalf("an organisation without retired rows was refused: %v", err)
	}
	// integer against bigint and varchar against text are the same kind;
	// text against bytea is not. (A different numeric scale or timestamp
	// kind passes this check and is then caught by the transfer's digest.)
	err := manager.Copy(ctx, 1, "shared", "fresh", false)
	if err == nil || !strings.Contains(err.Error(), "retained table old_items") || !strings.Contains(err.Error(), `column "body" has another type`) {
		t.Fatalf("a genuine conflict was not refused by column: %v", err)
	}
	run(t, fresh, "ALTER TABLE "+fresh.table("old_items")+" ALTER COLUMN body TYPE TEXT USING NULL")
	if err := manager.Copy(ctx, 1, "shared", "fresh", false); err != nil {
		t.Fatalf("compatible column types were refused: %v", err)
	}
	if got := rowsOf(t, fresh, "old_lists", 1, "id", "title", "amount::numeric(10,2)::text"); !slices.Equal(got, []string{"1|first list|12.50", "2|<null>|<null>"}) {
		t.Fatalf("carried lists = %q", got)
	}
}

func TestPostgreSQLRetiredTablesInAForeignKeyCycleAreStillCarried(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	shared := stores["shared"]
	// The removed module's lists point at a default item and items at lists.
	// PostgreSQL can postpone only a constraint declared DEFERRABLE, so the
	// back-reference is one. Both stores hold the real tables.
	isolated := stores["isolated"]
	retire(t, isolated,
		"CREATE TABLE "+isolated.table("old_lists")+" (tenant_id BIGINT NOT NULL,id BIGSERIAL,title VARCHAR(80),amount NUMERIC(10,2),active BOOLEAN NOT NULL DEFAULT true,made_at TIMESTAMPTZ,payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
		"CREATE TABLE "+isolated.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,list_id) REFERENCES "+isolated.table("old_lists")+"(tenant_id,id))")
	for _, store := range []connection{shared, isolated} {
		run(t, store, "ALTER TABLE "+store.table("old_lists")+" ADD COLUMN default_item BIGINT")
		run(t, store, "ALTER TABLE "+store.table("old_lists")+" ADD FOREIGN KEY (tenant_id, default_item) REFERENCES "+store.table("old_items")+" (tenant_id, id) DEFERRABLE")
	}
	run(t, shared, "UPDATE "+shared.table("old_lists")+" SET default_item = 10 WHERE id = 1")
	cycleScenario(t, manager, ctx)

	// A cycle of ordinary (not deferrable) constraints that holds data
	// cannot be postponed on PostgreSQL. It fails as it did while the module
	// was installed: loudly, and nothing is half-deleted.
	run(t, shared, "ALTER TABLE "+shared.table("old_lists")+" ALTER CONSTRAINT old_lists_tenant_id_default_item_fkey NOT DEFERRABLE")
	if err := manager.Cleanup(ctx, "shared", 1); err == nil {
		t.Fatal("a non-deferrable cycle with data was expected to be refused by the engine")
	}
	if got := rowsOf(t, shared, "old_items", 1, "id"); len(got) != 2 {
		t.Fatalf("a failed cleanup deleted rows: %v", got)
	}
	// Reads are unaffected.
	if got := tableNames(archive(t, manager, 1, "shared").tables); len(got) != 4 {
		t.Fatalf("snapshot tables = %v", got)
	}
}

// A restore has no read-back digest. Into a real table whose column would
// round or shift the archived values it refuses by column; true widenings
// are accepted.
func TestPostgreSQLRestoreRefusesALossyColumnType(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	fresh := stores["fresh"]
	create := func(amount, madeAt, title, id string) {
		t.Helper()
		run(t, fresh, "DROP TABLE IF EXISTS "+fresh.table("old_items"))
		run(t, fresh, "DROP TABLE IF EXISTS "+fresh.table("old_lists"))
		retire(t, fresh,
			"CREATE TABLE "+fresh.table("old_lists")+" (tenant_id BIGINT NOT NULL,id "+id+" NOT NULL,title "+title+",amount "+amount+",active BOOLEAN NOT NULL DEFAULT true,made_at "+madeAt+",payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
			"CREATE TABLE "+fresh.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id))")
	}
	source := archive(t, manager, 1, "shared")
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "fresh")
	attempt := 0
	restore := func() error {
		attempt++
		return manager.ImportSnapshot(target, 1, source, corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: fmt.Sprintf("lossy-%d", attempt)})
	}
	for name, test := range map[string]struct{ amount, madeAt, title, id, column string }{
		"numeric scale":    {"NUMERIC(10,0)", "TIMESTAMPTZ", "VARCHAR(80)", "BIGINT", "amount"},
		"timestamp kind":   {"NUMERIC(10,2)", "TIMESTAMP(0)", "VARCHAR(80)", "BIGINT", "made_at"},
		"narrower integer": {"NUMERIC(10,2)", "TIMESTAMPTZ", "VARCHAR(80)", "INTEGER", "id"},
	} {
		create(test.amount, test.madeAt, test.title, test.id)
		err := restore()
		if err == nil || !strings.Contains(err.Error(), "retained table old_lists") || !strings.Contains(err.Error(), fmt.Sprintf("column %q has another type", test.column)) {
			t.Fatalf("%s: a lossy restore was not refused by column: %v", name, err)
		}
		if got := count(t, manager, 1, "fresh", "old_lists"); got != 0 {
			t.Fatalf("%s: a refused restore wrote %d rows", name, got)
		}
	}
	// A shorter character column is not converted by the engine: a value
	// that does not fit is refused there, loudly, and nothing is written.
	create("NUMERIC(10,2)", "TIMESTAMPTZ", "VARCHAR(5)", "BIGINT")
	if err := restore(); err == nil || !strings.Contains(err.Error(), "old_lists") {
		t.Fatalf("a value too long for the column was restored: %v", err)
	}
	if got := count(t, manager, 1, "fresh", "old_lists"); got != 0 {
		t.Fatalf("a refused restore wrote %d rows", got)
	}
	// Wider character types keep every value.
	create("NUMERIC(10,2)", "TIMESTAMPTZ", "TEXT", "BIGINT")
	if err := restore(); err != nil {
		t.Fatalf("a widening restore was refused: %v", err)
	}
	if got := rowsOf(t, fresh, "old_lists", 1, listColumns...); !slices.Equal(got, wantPostgresLists) {
		t.Fatalf("restored lists = %q", got)
	}
}

// The type check needs both sides' types. When one side has none (a column
// outside the type grammar hides the archive's types, or the target's), the
// read-back comparison still refuses a restore that would change values.
func TestPostgreSQLRestoreIsVerifiedWhenTypesCannotBeCompared(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	shared, fresh := stores["shared"], stores["fresh"]
	domain := quote(fresh.config.Schema) + `."Label"`
	run(t, fresh, "CREATE DOMAIN "+domain+" AS text")
	lossy := func(title string) {
		t.Helper()
		run(t, fresh, "DROP TABLE IF EXISTS "+fresh.table("old_items"))
		run(t, fresh, "DROP TABLE IF EXISTS "+fresh.table("old_lists"))
		retire(t, fresh,
			"CREATE TABLE "+fresh.table("old_lists")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,title "+title+",amount NUMERIC(10,0),active BOOLEAN NOT NULL DEFAULT true,made_at TIMESTAMP(0),payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
			"CREATE TABLE "+fresh.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id))")
	}
	target := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "fresh")
	attempt := 0
	restore := func(source restoreRows) error {
		attempt++
		return manager.ImportSnapshot(target, 1, source, corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: fmt.Sprintf("unknown-%d", attempt)})
	}
	refused := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "retained table old_lists") {
			t.Fatalf("%s: a lossy restore was not refused: %v", name, err)
		}
		if got := count(t, manager, 1, "fresh", "old_lists"); got != 0 {
			t.Fatalf("%s: a refused restore wrote %d rows", name, got)
		}
	}
	typed := archive(t, manager, 1, "shared")

	// A target table with one column outside the grammar: its other columns
	// are still compared, and the numeric scale is refused by name.
	lossy(domain)
	err := restore(typed)
	refused("mixed target", err)
	if !strings.Contains(err.Error(), `column "amount" has another type`) {
		t.Fatalf("mixed target: the comparable column was not named: %v", err)
	}

	// An archive that recorded no types at all: nothing can be compared, so
	// the rounded amount is caught by reading the rows back.
	bare := archive(t, manager, 1, "shared")
	for i := range bare.tables {
		bare.tables[i].Engine, bare.tables[i].ColumnTypes = "", nil
	}
	lossy("TEXT")
	err = restore(bare)
	refused("archive without types", err)
	if !strings.Contains(err.Error(), "restore verification failed") {
		t.Fatalf("archive without types: not refused by verification: %v", err)
	}

	// The same archives into a store whose columns keep every value restore.
	// (Another store: a pooled connection caches the plan of the read-back.)
	kept := stores["isolated"]
	run(t, kept, "CREATE DOMAIN "+quote(kept.config.Schema)+`."Label" AS text`)
	retire(t, kept,
		"CREATE TABLE "+kept.table("old_lists")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,title "+quote(kept.config.Schema)+`."Label"`+",amount NUMERIC(12,2),active BOOLEAN NOT NULL DEFAULT true,made_at TIMESTAMPTZ,payload JSONB,digest BYTEA,PRIMARY KEY(tenant_id,id))",
		"CREATE TABLE "+kept.table("old_items")+" (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,list_id BIGINT NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id))")
	into := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "isolated")
	if err := manager.ImportSnapshot(into, 1, bare, corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "kept-bare"}); err != nil {
		t.Fatalf("a value-preserving restore was refused: %v", err)
	}
	// And the typed archive: numeric(10,2) into numeric(12,2) is a widening.
	if err := manager.ImportSnapshot(into, 1, typed, corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "kept-typed"}); err != nil {
		t.Fatalf("a widening restore was refused: %v", err)
	}
	if got := rowsOf(t, kept, "old_lists", 1, "id", "title", "amount::text"); !slices.Equal(got, []string{"1|first list|12.50", "2|<null>|<null>"}) {
		t.Fatalf("restored lists = %q", got)
	}
	_ = shared
}
