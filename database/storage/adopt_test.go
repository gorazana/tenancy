package storage

import (
	"context"
	"github.com/goravel/framework/contracts/database/schema"
	"slices"
	"strings"
	"testing"
)

// copyNotes turns the isolated store's notes table into a data-only copy, as
// a store holds it after receiving a removed module's rows: other column
// types, no defaults, and a tenant_retained_copies record.
func copyNotes(t *testing.T, c connection, extra string) {
	t.Helper()
	run(t, c, "DROP TABLE notes")
	run(t, c, "CREATE TABLE notes (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value BLOB"+extra+",PRIMARY KEY(tenant_id,id))")
	run(t, c, "CREATE TABLE IF NOT EXISTS "+retainedCopies+" (name VARCHAR(255) PRIMARY KEY)")
	run(t, c, "INSERT INTO "+retainedCopies+" (name) VALUES ('notes')")
	run(t, c, "INSERT INTO notes (tenant_id,id,value) VALUES (1,1,'kept'),(2,1,'other organisation')")
}

// P3: re-adding a module whose rows sit in a data-only copy rebuilds the real
// table through the module's migration and moves the rows in.
func TestMigrateRebuildsADataOnlyCopyAsTheRealTable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	isolated := scoped(t, f.manager, "isolated")
	copyNotes(t, isolated, "")
	before := f.calls[isolated.config.Database]
	if err := f.manager.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if f.calls[isolated.config.Database] != before+1 {
		t.Fatal("the module's migration did not run again for the adopted table")
	}
	if types := sqliteTypes(t, isolated, "notes"); !slices.Equal(types, []string{"tenant_id:integer", "id:integer", "value:text"}) {
		t.Fatalf("notes is still the copy: %v", types)
	}
	if got := rowsOf(t, isolated, "notes", 1, "id", "value"); !slices.Equal(got, []string{"1|kept"}) {
		t.Fatalf("rows = %v", got)
	}
	if got := rowsOf(t, isolated, "notes", 2, "id", "value"); !slices.Equal(got, []string{"1|other organisation"}) {
		t.Fatalf("other organisation rows = %v", got)
	}
	if hasTable(t, isolated, "notes__retained") {
		t.Fatal("aside copy left behind")
	}
	if copies, err := f.manager.RetainedCopies(ctx, "isolated"); err != nil || len(copies) != 0 {
		t.Fatalf("copy record left behind: %v %v", copies, err)
	}
	// Idempotent: nothing more to adopt.
	if err := f.manager.Migrate(ctx, "isolated"); err != nil || f.calls[isolated.config.Database] != before+1 {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestMigrateRefusesRetainedRowsThatDoNotFit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	isolated := scoped(t, f.manager, "isolated")
	copyNotes(t, isolated, ",legacy_flag INTEGER")
	for range 2 {
		err := f.manager.Migrate(ctx, "isolated")
		if err == nil || !strings.Contains(err.Error(), "do not fit") || !strings.Contains(err.Error(), "legacy_flag") || !strings.Contains(err.Error(), "notes__retained") {
			t.Fatalf("rows that do not fit were accepted: %v", err)
		}
		if !hasTable(t, isolated, "notes__retained") || len(rowsOf(t, isolated, "notes__retained", 1, "id")) != 1 {
			t.Fatal("the retained rows were not kept aside")
		}
	}
	// Once the operator resolves it, the next run completes the adoption.
	run(t, isolated, "ALTER TABLE notes__retained DROP COLUMN legacy_flag")
	if err := f.manager.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, isolated, "notes", 1, "value"); !slices.Equal(got, []string{"kept"}) || hasTable(t, isolated, "notes__retained") {
		t.Fatalf("resumed adoption = %v", got)
	}
}

// On PostgreSQL the copy's primary key constraint moves aside with it, so the
// real table is created with its conventional constraint name.
func TestMigrateRebuildsADataOnlyCopyOnPostgreSQL(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	isolated := stores["isolated"]
	run(t, isolated, "DROP TABLE "+isolated.table("notes"))
	run(t, isolated, "CREATE TABLE "+isolated.table("notes")+" (tenant_id bigint NOT NULL,id bigint NOT NULL,value character varying(40),PRIMARY KEY(tenant_id,id))")
	run(t, isolated, "CREATE TABLE IF NOT EXISTS "+isolated.table(retainedCopies)+" (name VARCHAR(255) PRIMARY KEY)")
	run(t, isolated, "INSERT INTO "+isolated.table(retainedCopies)+" (name) VALUES ('notes')")
	run(t, isolated, "INSERT INTO "+isolated.table("notes")+" (tenant_id,id,value) VALUES (1,1,'kept'),(2,1,'other organisation')")
	if err := manager.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	var kind, constraint string
	if err := isolated.pool.QueryRowContext(ctx, "SELECT format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'value'", isolated.table("notes")).Scan(&kind); err != nil || kind != "text" {
		t.Fatalf("notes is still the copy: %q %v", kind, err)
	}
	if err := isolated.pool.QueryRowContext(ctx, "SELECT conname FROM pg_constraint WHERE conrelid = $1::regclass AND contype = 'p'", isolated.table("notes")).Scan(&constraint); err != nil || constraint != "notes_pkey" {
		t.Fatalf("primary key = %q %v", constraint, err)
	}
	if got := rowsOf(t, isolated, "notes", 1, "id", "value"); !slices.Equal(got, []string{"1|kept"}) || hasTable(t, isolated, "notes__retained") {
		t.Fatalf("rows = %v", got)
	}
}

// Review finding 3: a copy inferred from an archive holds text where the real
// table has bigint, jsonb or uuid. Values that fit move; one that does not is
// refused.
func TestAdoptionConvertsCopyTypesOnPostgreSQL(t *testing.T) {
	manager, stores, ctx := postgresRetiredFixture(t)
	isolated := stores["isolated"]
	real := "CREATE TABLE " + isolated.table("notes") + " (tenant_id bigint NOT NULL,id bigint NOT NULL,value character varying(8),owner_id bigint,meta jsonb,ref uuid,PRIMARY KEY(tenant_id,id))"
	copied := "CREATE TABLE " + isolated.table("notes") + " (tenant_id bigint NOT NULL,id bigint NOT NULL,value text,owner_id text,meta text,ref text,PRIMARY KEY(tenant_id,id))"
	setup := func(rows string) {
		t.Helper()
		run(t, isolated, "DROP TABLE IF EXISTS "+isolated.table("notes__retained"))
		run(t, isolated, "DROP TABLE "+isolated.table("notes"))
		run(t, isolated, copied)
		run(t, isolated, "CREATE TABLE IF NOT EXISTS "+isolated.table(retainedCopies)+" (name VARCHAR(255) PRIMARY KEY)")
		run(t, isolated, "INSERT INTO "+isolated.table(retainedCopies)+" (name) VALUES ('notes') ON CONFLICT DO NOTHING")
		run(t, isolated, "INSERT INTO "+isolated.table("notes")+" (tenant_id,id,value,owner_id,meta,ref) VALUES "+rows)
	}
	// The real table has the richer types: the migration must create them.
	original := manager.migrations[0].Up
	t.Cleanup(func() { manager.migrations[0].Up = original })
	manager.migrations[0].Up = func(ctx context.Context, s schema.Schema) error {
		if _, err := isolated.pool.ExecContext(ctx, strings.Replace(real, "CREATE TABLE ", "CREATE TABLE IF NOT EXISTS ", 1)); err != nil {
			return err
		}
		return original(ctx, s)
	}
	manager.tables[0].Columns = []string{"tenant_id", "id", "value", "owner_id", "meta", "ref"}
	manager.byName["notes"] = manager.tables[0]

	setup("(1,1,'kept',NULL,NULL,NULL),(1,2,'full','42','{\"k\": 1}','8f2b6c1e-0d5a-4c1b-9a0e-3f1b2c3d4e5f')")
	if err := manager.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, isolated, "notes", 1, "id", "owner_id", "meta::text", "ref::text"); !slices.Equal(got, []string{"1|<null>|<null>|<null>", "2|42|{\"k\": 1}|8f2b6c1e-0d5a-4c1b-9a0e-3f1b2c3d4e5f"}) {
		t.Fatalf("rows = %v", got)
	}

	// A value that does not convert, or would change, stays aside and is
	// reported (review recheck c): never truncated, never reinterpreted.
	for name, row := range map[string]string{
		"not a number":       "(1,3,'bad','not a number',NULL,NULL)",
		"too long":           "(1,3,'far too long',NULL,NULL,NULL)",
		"leading zeros":      "(1,3,'zeros','007',NULL,NULL)",
		"padded number":      "(1,3,'padded',' 7',NULL,NULL)",
		"duplicate json key": "(1,3,'dup',NULL,'{\"a\": 1, \"a\": 2}',NULL)",
	} {
		run(t, isolated, "DELETE FROM "+isolated.table("notes"))
		setup(row)
		if err := manager.Migrate(ctx, "isolated"); err == nil || !strings.Contains(err.Error(), "do not fit") || !hasTable(t, isolated, "notes__retained") {
			t.Fatalf("%s: a value that does not fit was accepted: %v", name, err)
		}
		if got := rowsOf(t, isolated, "notes", 1, "id"); len(got) != 0 {
			t.Fatalf("%s: rows moved despite the refusal: %v", name, got)
		}
	}
}

// Review finding 7: an adoption stops, then the module is removed again (its
// tables are retired). The aside copy gets its name back as a data-only copy,
// so the store is valid and the rows are carried.
func TestRemovedAgainAfterAStoppedAdoption(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	isolated := scoped(t, f.manager, "isolated")
	copyNotes(t, isolated, ",legacy_flag INTEGER")
	if err := f.manager.Migrate(ctx, "isolated"); err == nil || !hasTable(t, isolated, "notes__retained") {
		t.Fatalf("the adoption did not stop: %v", err)
	}
	if err := f.manager.verifyRegistry(ctx, isolated); err == nil || !strings.Contains(err.Error(), "run tenant:migrate to finish or undo it") {
		t.Fatalf("the aside copy is not explained: %v", err)
	}
	// module:remove again: notes is no longer registered, it is retired.
	removed, err := NewManager(f.orm, &testSchema{orm: f.orm}, f.config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := removed.DeclareRetired("notes"); err != nil {
		t.Fatal(err)
	}
	if err := removed.Migrate(ctx, "isolated"); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, isolated, "notes__retained") || len(rowsOf(t, isolated, "notes", 1, "id", "legacy_flag")) != 1 {
		t.Fatal("the aside copy was not restored as notes")
	}
	if copied, err := isolated.isRetainedCopy(ctx, isolated.pool, "notes"); err != nil || !copied {
		t.Fatalf("notes is not recorded as a data-only copy again: %v", err)
	}
}
