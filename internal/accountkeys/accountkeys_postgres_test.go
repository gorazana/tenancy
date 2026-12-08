package accountkeys

import (
	"database/sql"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	"os"
	"strings"
	"testing"
	"time"
)

// Run against an explicitly supplied disposable PostgreSQL instance. The proof
// uses temporary uniquely named schemas and never touches application schemas.
func TestDetachAccountForeignKeysPostgresSchemaIsolation(t *testing.T) {
	dsn := os.Getenv("GORAZANA_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set GORAZANA_TEST_POSTGRES_DSN for the PostgreSQL migration gate")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx := t.Context()
	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	namespaces := []string{"account_port_a_" + suffix, "account_port_b_" + suffix}
	for _, ns := range namespaces {
		if _, err := pool.ExecContext(ctx, "CREATE SCHEMA "+quoteIdentifier(ns)); err != nil {
			t.Fatal(err)
		}
		defer pool.Exec("DROP SCHEMA " + quoteIdentifier(ns) + " CASCADE")
		qualified := func(table string) string { return quoteIdentifier(ns) + "." + quoteIdentifier(table) }
		for _, statement := range []string{
			"CREATE TABLE " + qualified("tenants") + " (id bigint PRIMARY KEY)",
			"CREATE TABLE " + qualified("identities") + " (tenant_id bigint, id bigint, PRIMARY KEY(tenant_id,id))",
			"CREATE TABLE " + qualified("workspace") + " (tenant_id bigint, user_id bigint, note text, PRIMARY KEY(tenant_id,user_id), FOREIGN KEY(tenant_id) REFERENCES " + qualified("tenants") + "(id) ON DELETE CASCADE, FOREIGN KEY(tenant_id,user_id) REFERENCES " + qualified("identities") + "(tenant_id,id) ON DELETE CASCADE)",
			"INSERT INTO " + qualified("tenants") + " VALUES(1)",
			"INSERT INTO " + qualified("identities") + " VALUES(1,41)",
			"INSERT INTO " + qualified("workspace") + " VALUES(1,41,'preserved')",
		} {
			if _, err := pool.ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	selected := namespaces[1]
	for range 2 {
		if err := detachPostgresAccountForeignKeys(ctx, pool, selected, "workspace"); err != nil {
			t.Fatal(err)
		}
	}
	for i, ns := range namespaces {
		qualified := func(table string) string { return quoteIdentifier(ns) + "." + quoteIdentifier(table) }
		if _, err := pool.ExecContext(ctx, "DELETE FROM "+qualified("identities")); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qualified("workspace")).Scan(&count); err != nil || count != i {
			t.Fatalf("schema %d retained rows=%d error=%v", i, count, err)
		}
		if i == 1 {
			if _, err := pool.ExecContext(ctx, "INSERT INTO "+qualified("workspace")+" VALUES(999,42,'bad')"); err == nil || !strings.Contains(err.Error(), "foreign key") {
				t.Fatalf("tenant constraint lost: %v", err)
			}
			if _, err := pool.ExecContext(ctx, "DELETE FROM "+qualified("tenants")); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qualified("workspace")).Scan(&count); err != nil || count != 0 {
				t.Fatalf("tenant cascade lost: %d %v", count, err)
			}
		}
	}
}
