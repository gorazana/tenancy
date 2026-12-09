package storage

import (
	"context"
	"slices"
	"testing"

	"github.com/goravel/framework/contracts/database/schema"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/module"
)

func TestAdoptionReplaysOnlyOwningModulesMigrationsInOrder(t *testing.T) {
	f := newFixture(t)
	r := module.NewRegistry(fixtureCore(), fixtureModule(t, "fixture", []string{"notes"}), fixtureModule(t, "alpha", []string{"a_one", "a_two"}), fixtureModule(t, "beta", []string{"b_one"}))
	coredatabase.ScopedMigrations.Add(r.Registrar("fixture"), f.manager.migrations[0].ScopedMigration)
	var calls []string
	migration := func(signature string, queries ...string) coredatabase.ScopedMigration {
		return coredatabase.ScopedMigration{Signature: signature, Up: func(ctx context.Context, s schema.Schema) error {
			calls = append(calls, signature)
			db := testOrmOf(s.Orm()).pool
			for _, query := range queries {
				if _, err := db.ExecContext(ctx, query); err != nil {
					return err
				}
			}
			return nil
		}}
	}
	coredatabase.ScopedMigrations.Add(r.Registrar("alpha"),
		migration("alpha_one", "CREATE TABLE IF NOT EXISTS a_one (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))"),
		migration("alpha_two", "CREATE TABLE IF NOT EXISTS a_two (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))", "CREATE INDEX IF NOT EXISTS a_one_value ON a_one(value)"))
	coredatabase.ScopedMigrations.Add(r.Registrar("beta"), migration("beta_one", "CREATE TABLE IF NOT EXISTS b_one (tenant_id INTEGER NOT NULL,id INTEGER NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))"))
	m, err := NewManager(f.orm, &testSchema{orm: f.orm}, f.config, r)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = m.Prepare(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"alpha_one", "alpha_two", "beta_one"}) {
		t.Fatalf("initial order: %v", calls)
	}
	c := scoped(t, m, "shared")
	for _, q := range []string{
		"INSERT INTO a_one VALUES (1,1,'adopt')",
		"INSERT INTO a_two VALUES (1,2,'keep')",
		"INSERT INTO b_one VALUES (1,3,'unrelated')",
		"DROP INDEX a_one_value",
		"CREATE TABLE IF NOT EXISTS tenant_retained_copies (name VARCHAR(255) PRIMARY KEY)",
		"INSERT INTO tenant_retained_copies(name) VALUES ('a_one')",
	} {
		if _, err := c.pool.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var schemaBefore string
	if err = c.pool.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE name='a_two'").Scan(&schemaBefore); err != nil {
		t.Fatal(err)
	}
	calls, migrateCalls = nil, nil
	t.Cleanup(func() { migrateCalls = nil })
	if err = m.Prepare(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"alpha_one", "alpha_two"}) {
		t.Fatalf("adoption replay: %v", calls)
	}
	// ADR-23 R61.7.3: one runner call, with exactly the adopted module's
	// signatures to reapply; tenancy calls no Up itself.
	if len(migrateCalls) != 1 || !slices.Equal(migrateCalls[0].reapply, []string{"alpha_one", "alpha_two"}) {
		t.Fatalf("runner calls %+v; want one reapplying alpha_one, alpha_two", migrateCalls)
	}
	for name, want := range map[string]string{"a_one": "adopt", "a_two": "keep", "b_one": "unrelated"} {
		var value string
		if err = c.pool.QueryRowContext(ctx, "SELECT value FROM "+name+" WHERE tenant_id=1").Scan(&value); err != nil || value != want {
			t.Fatalf("%s row changed: %q %v", name, value, err)
		}
	}
	var schemaAfter string
	if err = c.pool.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE name='a_two'").Scan(&schemaAfter); err != nil || schemaAfter != schemaBefore {
		t.Fatalf("unadopted table schema changed: %v", err)
	}
	var index, history, unique, aside int
	for _, q := range []struct {
		query  string
		result *int
		want   int
	}{
		{"SELECT count(*) FROM sqlite_master WHERE type='index' AND name='a_one_value'", &index, 1},
		{"SELECT count(*) FROM core_scoped_migrations", &history, 4},
		{"SELECT count(DISTINCT signature) FROM core_scoped_migrations", &unique, 4},
		{"SELECT count(*) FROM sqlite_master WHERE name='a_one__retained'", &aside, 0},
	} {
		if err = c.pool.QueryRowContext(ctx, q.query).Scan(q.result); err != nil || *q.result != q.want {
			t.Fatalf("%s: %d %v", q.query, *q.result, err)
		}
	}
	calls = nil
	if err = m.Prepare(ctx, "shared"); err != nil || len(calls) != 0 {
		t.Fatalf("recorded migrations replayed without an adoption: %v %v", calls, err)
	}
}
