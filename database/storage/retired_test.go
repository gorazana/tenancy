package storage

import (
	"context"
	"strings"
	"testing"
)

// retire creates the tables a removed module left in a store. Their
// migration no longer exists, so only the store knows them.
func retire(t *testing.T, c connection, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := c.pool.ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	retiredParents  = "CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,title TEXT,PRIMARY KEY(tenant_id,id))"
	retiredChildren = "CREATE TABLE old_items (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,list_id INTEGER NOT NULL,body TEXT,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,list_id) REFERENCES old_lists(tenant_id,id))"
)

// RS2-3.1: before the registry existed, every tenant:migrate, snapshot,
// restore and transfer failed on a removed module's tables.
func TestRegistryCheckAcceptsDeclaredRetiredTables(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	shared := scoped(t, f.manager, "shared")
	retire(t, shared, retiredParents, retiredChildren)
	if err := f.manager.Prepare(ctx, "shared"); err == nil || !strings.Contains(err.Error(), "tenant table old_") || !strings.Contains(err.Error(), "missing from the migration registry") {
		t.Fatalf("an undeclared removed table was accepted: %v", err)
	}
	if err := f.manager.DeclareRetired("old_lists", "old_items"); err != nil {
		t.Fatal(err)
	}
	// The store that holds them and the store that never did are both valid.
	for _, name := range []string{"shared", "isolated"} {
		if err := f.manager.Prepare(ctx, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := f.manager.ValidateTransfer(ctx, "shared", "isolated"); err != nil {
		t.Fatal(err)
	}
	// Other unknown tenant data is still refused.
	retire(t, shared, "CREATE TABLE stray_rows (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,PRIMARY KEY(tenant_id,id))")
	if err := f.manager.Prepare(ctx, "shared"); err == nil || !strings.Contains(err.Error(), "tenant table stray_rows is missing from the migration registry") {
		t.Fatalf("unregistered tenant data ignored: %v", err)
	}
}

func TestDeclareRetiredRejectsContradictions(t *testing.T) {
	f := newFixture(t)
	if err := f.manager.DeclareLandlord("job_runs"); err != nil {
		t.Fatal(err)
	}
	for name, table := range map[string]string{
		"registered tenant table": "notes", "landlord table": "job_runs", "reserved table": "core_scoped_migrations", "invalid name": "Old Items",
	} {
		if err := f.manager.DeclareRetired(table); err == nil {
			t.Errorf("%s %q was declared retired", name, table)
		}
	}
	if err := f.manager.DeclareRetired("old_lists"); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.DeclareRetired("old_lists"); err == nil {
		t.Error("a retired table was declared twice")
	}
	if err := f.manager.DeclareLandlord("old_lists"); err == nil {
		t.Error("a retired tenant table was declared as a landlord table")
	}
}

func TestRetiredTablesMustStayCarriable(t *testing.T) {
	t.Run("primary key", func(t *testing.T) {
		f := newFixture(t)
		retire(t, scoped(t, f.manager, "shared"), "CREATE TABLE old_lists (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL)")
		if err := f.manager.DeclareRetired("old_lists"); err != nil {
			t.Fatal(err)
		}
		if err := f.manager.Prepare(context.Background(), "shared"); err == nil || !strings.Contains(err.Error(), "no primary key") {
			t.Fatalf("a retired table without a primary key was accepted: %v", err)
		}
	})
	t.Run("ownership in foreign keys", func(t *testing.T) {
		f := newFixture(t)
		retire(t, scoped(t, f.manager, "shared"), retiredParents,
			"CREATE TABLE old_items (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,list_id INTEGER NOT NULL,PRIMARY KEY(tenant_id,id),FOREIGN KEY(list_id) REFERENCES old_lists(id))")
		if err := f.manager.DeclareRetired("old_lists", "old_items"); err != nil {
			t.Fatal(err)
		}
		if err := f.manager.Prepare(context.Background(), "shared"); err == nil || !strings.Contains(err.Error(), "must include tenant_id") {
			t.Fatalf("a retired foreign key without tenant ownership was accepted: %v", err)
		}
	})
	// An installed module cannot depend on a removed one.
	t.Run("registered table referencing a retired table", func(t *testing.T) {
		f := newFixture(t)
		shared := scoped(t, f.manager, "shared")
		retire(t, shared, retiredParents, "DROP TABLE notes",
			"CREATE TABLE notes (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,id) REFERENCES old_lists(tenant_id,id))")
		if err := f.manager.DeclareRetired("old_lists"); err != nil {
			t.Fatal(err)
		}
		if err := f.manager.Prepare(context.Background(), "shared"); err == nil || !strings.Contains(err.Error(), "references landlord or unregistered table") {
			t.Fatalf("a registered table referencing a retired table was accepted: %v", err)
		}
	})
}
