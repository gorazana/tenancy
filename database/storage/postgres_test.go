package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/schema"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// TENANCY_TEST_POSTGRES_DSN must point to a disposable test cluster. This test
// creates only uniquely named schemas and drops those schemas on completion.
func TestPostgreSQLTenantStorage(t *testing.T) {
	dsn := os.Getenv("TENANCY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL DSN not supplied")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := pool.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	prefix := "tenancy_" + strings.ToLower(rand.Text())
	connections := map[string]*testORM{}
	for _, name := range []string{"landlord", "shared", "isolated"} {
		namespace := prefix + "_" + name
		if _, err := pool.ExecContext(ctx, "CREATE SCHEMA "+quote(namespace)); err != nil {
			t.Fatal(err)
		}
		defer pool.ExecContext(context.Background(), "DROP SCHEMA "+quote(namespace)+" CASCADE")
		connections[name] = &testORM{pool: pool, configuration: database.Config{Driver: "PostgreSQL", Database: "postgres", Schema: namespace}, connections: connections}
	}
	root := connections["landlord"]
	cfg := &testConfig{values: map[string]any{"database.default": "landlord", "tenancy.shared_connection": "shared", "database.connections.landlord": true, "database.connections.shared": true, "database.connections.isolated": true, "database.connections.alias": true}}
	connections["alias"] = connections["shared"]
	for name, selected := range connections {
		cfg.values["database.connections."+name+".schema"] = selected.configuration.Schema
	}
	tables := []tenancycontracts.TenantTableDefinition{
		{Name: "notes", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"tenant_id", "id"}},
		{Name: "children", Columns: []string{"tenant_id", "id", "note_id"}, PrimaryKey: []string{"tenant_id", "id"}},
		{Name: "serial_keys", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"id"}},
		{Name: "identity_keys", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"id"}},
		{Name: "descending_keys", Columns: []string{"tenant_id", "id", "value"}, PrimaryKey: []string{"id"}},
	}
	migration := fixtureMigration{Signature: "postgres_tenant_tables", Tables: tables, Up: func(ctx context.Context, s schema.Schema) error {
		c := connection{pool: pool, config: s.Orm().Config()}
		queries := []string{
			"CREATE TABLE IF NOT EXISTS " + c.table("notes") + " (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,value TEXT,PRIMARY KEY(tenant_id,id))",
			"CREATE TABLE IF NOT EXISTS " + c.table("children") + " (tenant_id BIGINT NOT NULL,id BIGINT NOT NULL,note_id BIGINT NOT NULL,PRIMARY KEY(tenant_id,id),FOREIGN KEY(tenant_id,note_id) REFERENCES " + c.table("notes") + "(tenant_id,id))",
			"CREATE TABLE IF NOT EXISTS " + c.table("serial_keys") + " (tenant_id BIGINT NOT NULL,id BIGSERIAL PRIMARY KEY,value TEXT)",
			"CREATE TABLE IF NOT EXISTS " + c.table("identity_keys") + " (tenant_id BIGINT NOT NULL,id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,value TEXT)",
			"CREATE SEQUENCE IF NOT EXISTS " + c.table("descending_id_seq") + " INCREMENT BY -1 MINVALUE -9223372036854775808 MAXVALUE -1 START -1",
			"CREATE TABLE IF NOT EXISTS " + c.table("descending_keys") + " (tenant_id BIGINT NOT NULL,id BIGINT PRIMARY KEY DEFAULT nextval('" + c.table("descending_id_seq") + "'::regclass),value TEXT)",
			"ALTER SEQUENCE " + c.table("descending_id_seq") + " OWNED BY " + c.table("descending_keys") + ".id",
		}
		for _, query := range queries {
			if _, err := pool.ExecContext(ctx, query); err != nil {
				return err
			}
		}
		return nil
	}}
	manager, err := NewManager(root, &testSchema{orm: root}, cfg, fixtureRegistry(t, []fixtureMigration{migration}))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "isolated", "alias"} {
		if err := manager.Prepare(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	sharedID, err := manager.Identity(ctx, "shared")
	if err != nil {
		t.Fatal(err)
	}
	aliasID, err := manager.Identity(ctx, "alias")
	if err != nil || sharedID != aliasID {
		t.Fatalf("alias identity mismatch: %v", err)
	}
	if err := manager.Copy(ctx, 1, "shared", "alias", true); err == nil {
		t.Fatal("PostgreSQL alias resume permitted")
	}
	put(t, manager, 1, "shared", "notes", map[string]any{"id": 1, "value": "source"})
	put(t, manager, 1, "shared", "children", map[string]any{"id": 1, "note_id": 1})
	put(t, manager, 2, "isolated", "notes", map[string]any{"id": 1, "value": "protected"})
	for table, ids := range map[string][]int64{"serial_keys": {42, 1000}, "identity_keys": {77, 1001}, "descending_keys": {-5, -100}} {
		put(t, manager, 1, "shared", table, map[string]any{"id": ids[0], "value": "source"})
		put(t, manager, 2, "isolated", table, map[string]any{"id": ids[1], "value": "protected"})
	}
	if err := manager.Copy(ctx, 1, "shared", "isolated", false); err != nil {
		t.Fatal(err)
	}
	if valueFor(t, manager, 1, "shared") != "source" || valueFor(t, manager, 1, "isolated") != "source" || valueFor(t, manager, 2, "isolated") != "protected" {
		t.Fatal("PostgreSQL copy isolation failed")
	}
	isolated := connection{pool: pool, config: connections["isolated"].configuration}
	for table, minimum := range map[string]int64{"serial_keys": 1001, "identity_keys": 1002} {
		var id int64
		if err := pool.QueryRowContext(ctx, "INSERT INTO "+isolated.table(table)+" (tenant_id,value) VALUES (3,'automatic') RETURNING id").Scan(&id); err != nil || id < minimum {
			t.Fatalf("sequence not repaired for %s, id=%d err=%v", table, id, err)
		}
	}
	var descending int64
	if err := pool.QueryRowContext(ctx, "INSERT INTO "+isolated.table("descending_keys")+" (tenant_id,value) VALUES (3,'automatic') RETURNING id").Scan(&descending); err != nil || descending >= -100 {
		t.Fatalf("descending sequence not repaired: %d %v", descending, err)
	}
	if err := manager.Cleanup(ctx, "shared", 1); err != nil {
		t.Fatal(err)
	}
	put(t, manager, 1, "isolated", "notes", map[string]any{"id": 1, "value": "returned"})
	if err := manager.Copy(ctx, 1, "isolated", "shared", false); err != nil {
		t.Fatal(err)
	}
	if err := manager.Cleanup(ctx, "isolated", 1); err != nil {
		t.Fatal(err)
	}
	if valueFor(t, manager, 1, "shared") != "returned" || valueFor(t, manager, 2, "isolated") != "protected" {
		t.Fatal("PostgreSQL reverse transfer isolation failed")
	}
}
