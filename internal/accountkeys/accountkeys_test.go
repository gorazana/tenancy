package accountkeys

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

func TestDetachAccountForeignKeyPreservesReferencingViewsAndTriggers(t *testing.T) {
	for _, legacy := range []int{0, 1} {
		t.Run(fmt.Sprintf("legacy_alter_table=%d", legacy), func(t *testing.T) {
			pool := legacyMembershipFixture(t, "", "")
			for _, statement := range []string{
				fmt.Sprintf("PRAGMA legacy_alter_table = %d", legacy),
				"CREATE VIEW operator_tenants AS SELECT tenant_id, user_id, note FROM tenant_landlord_access",
				"CREATE TABLE operator_changes (user_id INTEGER)",
				"CREATE TRIGGER operator_changed AFTER INSERT ON operator_changes BEGIN UPDATE tenant_landlord_access SET note = 'updated by external trigger' WHERE user_id = NEW.user_id; END",
			} {
				if _, err := pool.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			if err := detachSQLiteAccountForeignKeys(t.Context(), pool, "tenant_landlord_access"); err != nil {
				t.Fatal(err)
			}
			var setting, count int
			if err := pool.QueryRow("PRAGMA legacy_alter_table").Scan(&setting); err != nil || setting != legacy {
				t.Fatalf("legacy alter setting changed: %d, %v", setting, err)
			}
			if _, err := pool.Exec("INSERT INTO operator_changes VALUES (41)"); err != nil {
				t.Fatalf("referencing trigger no longer works: %v", err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM operator_tenants WHERE user_id = 41 AND note = 'updated by external trigger'").Scan(&count); err != nil || count != 1 {
				t.Fatalf("referencing view or trigger changed: %d, %v", count, err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM membership_notes").Scan(&count); err != nil || count != 1 {
				t.Fatalf("incoming references changed: %d, %v", count, err)
			}
			if _, err := pool.Exec("DELETE FROM tenant_landlord_access WHERE tenant_id = 1 AND user_id = 41"); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM membership_notes").Scan(&count); err != nil || count != 0 {
				t.Fatalf("incoming foreign key no longer cascades: %d, %v", count, err)
			}
		})
	}
}

func TestDetachAccountForeignKeysToleratesPreexistingOrphansAcrossTables(t *testing.T) {
	pool := legacyMembershipFixture(t, "", "")
	for _, statement := range []string{
		"CREATE TABLE other_workspace (user_id INTEGER PRIMARY KEY, FOREIGN KEY(user_id) REFERENCES legacy_accounts(id))",
		"PRAGMA foreign_keys = OFF",
		"INSERT INTO tenant_landlord_access (tenant_id,user_id) VALUES (1,9001),(999,41)",
		"INSERT INTO other_workspace VALUES (9002)",
		"PRAGMA foreign_keys = ON",
	} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	var beforeID, afterID int
	if err := pool.QueryRow(`SELECT id FROM pragma_foreign_key_list('tenant_landlord_access') WHERE "from"='tenant_id'`).Scan(&beforeID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"tenant_landlord_access", "other_workspace"} {
		if err := detachSQLiteAccountForeignKeys(t.Context(), pool, table); err != nil {
			t.Fatalf("upgrade %s with preexisting orphans: %v", table, err)
		}
	}
	if err := pool.QueryRow(`SELECT id FROM pragma_foreign_key_list('tenant_landlord_access') WHERE "from"='tenant_id'`).Scan(&afterID); err != nil {
		t.Fatal(err)
	}
	if beforeID == afterID {
		t.Fatal("fixture did not exercise retained foreign-key ID renumbering")
	}
	var count int
	if err := pool.QueryRow("SELECT COUNT(*) FROM tenant_landlord_access").Scan(&count); err != nil || count != 4 {
		t.Fatalf("membership data changed: %d, %v", count, err)
	}
	if err := pool.QueryRow("SELECT COUNT(*) FROM other_workspace WHERE user_id=9002").Scan(&count); err != nil || count != 1 {
		t.Fatalf("other orphan data changed: %d, %v", count, err)
	}
	if err := pool.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 1 {
		t.Fatalf("preexisting retained tenant violation changed: %d, %v", count, err)
	}
	if err := pool.QueryRow("PRAGMA foreign_keys").Scan(&count); err != nil || count != 1 {
		t.Fatalf("foreign-key enforcement setting changed: %d, %v", count, err)
	}
}

func TestDetachAccountForeignKeysRejectsNewIncomingViolation(t *testing.T) {
	// A stored generated value is recalculated when copied. Simulate an
	// upgraded deterministic function producing a different referenced key.
	// Existing incoming rows must not be stranded by that change.
	generated := 1
	pool, err := sqlitedriver.Open(filepath.Join(t.TempDir(), "generated.sqlite"), func(conn *sqlite3.Conn) error {
		return conn.CreateFunction("fixture_key", 0, sqlite3.DETERMINISTIC|sqlite3.INNOCUOUS, func(ctx sqlite3.Context, _ ...sqlite3.Value) { ctx.ResultInt(generated) })
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA foreign_keys=ON",
		"CREATE TABLE legacy_accounts (id INTEGER PRIMARY KEY)",
		"INSERT INTO legacy_accounts VALUES (41)",
		"CREATE TABLE generated_workspace (id INTEGER PRIMARY KEY, user_id INTEGER, reference INTEGER GENERATED ALWAYS AS (fixture_key()) STORED UNIQUE, FOREIGN KEY(user_id) REFERENCES legacy_accounts(id))",
		"CREATE TABLE incoming_reference (reference INTEGER, FOREIGN KEY(reference) REFERENCES generated_workspace(reference))",
		"INSERT INTO generated_workspace (id,user_id) VALUES (1,41)",
		"INSERT INTO incoming_reference VALUES (1)",
	} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	generated = 2
	if err := detachSQLiteAccountForeignKeys(t.Context(), pool, "generated_workspace"); err == nil || !strings.Contains(err.Error(), "invalid foreign keys") {
		t.Fatalf("new incoming violation accepted or failed before validation: %v", err)
	}
	var value int
	if err := pool.QueryRow("SELECT reference FROM generated_workspace WHERE id=1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("failed rebuild changed stored data: %d, %v", value, err)
	}
	if err := pool.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&value); err != nil || value != 0 {
		t.Fatalf("failed rebuild stranded incoming reference: %d, %v", value, err)
	}
	if err := pool.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_list('generated_workspace')").Scan(&value); err != nil || value != 1 {
		t.Fatalf("failed rebuild removed account constraint: %d, %v", value, err)
	}
	if err := pool.QueryRow("PRAGMA foreign_keys").Scan(&value); err != nil || value != 1 {
		t.Fatalf("failed rebuild disabled enforcement: %d, %v", value, err)
	}
	if err := pool.QueryRow("PRAGMA legacy_alter_table").Scan(&value); err != nil || value != 0 {
		t.Fatalf("failed rebuild changed legacy alter mode: %d, %v", value, err)
	}
}

func legacyMembershipFixture(t *testing.T, prefix, accountConstraint string) *sql.DB {
	t.Helper()
	pool, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "landlord.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	for _, statement := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE " + quoteIdentifier(prefix+"legacy_accounts") + " (id INTEGER PRIMARY KEY)",
		"CREATE TABLE " + quoteIdentifier(prefix+"tenants") + " (id INTEGER PRIMARY KEY)",
		"INSERT INTO " + quoteIdentifier(prefix+"legacy_accounts") + " VALUES (41),(42)",
		"INSERT INTO " + quoteIdentifier(prefix+"tenants") + " VALUES (1),(2)",
		"CREATE TABLE " + quoteIdentifier(prefix+"tenant_landlord_access") + " (tenant_id INTEGER NOT NULL, user_id INTEGER NOT NULL" + accountConstraint + ", note TEXT NOT NULL DEFAULT 'comma, and (parentheses)' CHECK(length(note) > 0), PRIMARY KEY(tenant_id,user_id), FOREIGN KEY(tenant_id) REFERENCES " + quoteIdentifier(prefix+"tenants") + "(id) ON DELETE CASCADE" + tableAccountConstraint(prefix, accountConstraint) + ")",
		"CREATE INDEX " + quoteIdentifier(prefix+"membership_operator") + " ON " + quoteIdentifier(prefix+"tenant_landlord_access") + " (user_id)",
		"CREATE TABLE " + quoteIdentifier(prefix+"membership_audit") + " (user_id INTEGER)",
		"CREATE TRIGGER " + quoteIdentifier(prefix+"membership_inserted") + " AFTER INSERT ON " + quoteIdentifier(prefix+"tenant_landlord_access") + " BEGIN INSERT INTO " + quoteIdentifier(prefix+"membership_audit") + " VALUES (NEW.user_id); END",
		"INSERT INTO " + quoteIdentifier(prefix+"tenant_landlord_access") + " (tenant_id,user_id) VALUES (1,41),(2,42)",
		// A dependent table proves rebuilding cannot cascade through incoming keys.
		"CREATE TABLE " + quoteIdentifier(prefix+"membership_notes") + " (tenant_id INTEGER, user_id INTEGER, FOREIGN KEY(tenant_id,user_id) REFERENCES " + quoteIdentifier(prefix+"tenant_landlord_access") + "(tenant_id,user_id) ON DELETE CASCADE)",
		"INSERT INTO " + quoteIdentifier(prefix+"membership_notes") + " VALUES (1,41)",
	} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return pool
}

func tableAccountConstraint(prefix, inline string) string {
	if inline != "" {
		return ""
	}
	return ", CONSTRAINT \"legacy_account_fk\" FOREIGN KEY (\"user_id\") REFERENCES " + quoteIdentifier(prefix+"legacy_accounts") + "(id) ON DELETE CASCADE"
}

func TestDetachAccountForeignKeyPreservesMembershipDataAndSchema(t *testing.T) {
	for _, prefix := range []string{"", "app_"} {
		t.Run(prefix, func(t *testing.T) {
			pool := legacyMembershipFixture(t, prefix, "")
			table := prefix + "tenant_landlord_access"
			if err := detachSQLiteAccountForeignKeys(t.Context(), pool, table); err != nil {
				t.Fatal(err)
			}
			var original string
			if err := pool.QueryRow("SELECT sql FROM sqlite_master WHERE name = ?", table).Scan(&original); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(original, "legacy_accounts") || !strings.Contains(original, "CHECK(length(note) > 0)") {
				t.Fatalf("account reference retained or another constraint lost: %s", original)
			}
			var count int
			if err := pool.QueryRow("SELECT COUNT(*) FROM " + quoteIdentifier(table)).Scan(&count); err != nil || count != 2 {
				t.Fatalf("membership rows changed: %d, %v", count, err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM " + quoteIdentifier(prefix+"membership_notes")).Scan(&count); err != nil || count != 1 {
				t.Fatalf("incoming membership references cascaded: %d, %v", count, err)
			}
			if err := pool.QueryRow("PRAGMA foreign_keys").Scan(&count); err != nil || count != 1 {
				t.Fatalf("foreign-key setting changed: %d, %v", count, err)
			}
			// The provider's SQL table can now be removed without deleting access
			// rows; an external provider can own the newly assigned identifier.
			if _, err := pool.Exec("DROP TABLE " + quoteIdentifier(prefix+"legacy_accounts")); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec("INSERT INTO " + quoteIdentifier(table) + " (tenant_id,user_id) VALUES (1,9001)"); err != nil {
				t.Fatalf("membership still depends on an account table: %v", err)
			}
			if _, err := pool.Exec("INSERT INTO " + quoteIdentifier(table) + " (tenant_id,user_id) VALUES (1,9001)"); err == nil {
				t.Fatal("primary key was lost")
			}
			if _, err := pool.Exec("INSERT INTO " + quoteIdentifier(table) + " (tenant_id,user_id) VALUES (999,9001)"); err == nil {
				t.Fatal("tenant foreign key was lost")
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?", prefix+"membership_operator").Scan(&count); err != nil || count != 1 {
				t.Fatalf("operator index lost: %d, %v", count, err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM " + quoteIdentifier(prefix+"membership_audit") + " WHERE user_id = 9001").Scan(&count); err != nil || count != 1 {
				t.Fatalf("insert trigger lost: %d, %v", count, err)
			}
			if _, err := pool.Exec("DELETE FROM " + quoteIdentifier(prefix+"tenants") + " WHERE id = 1"); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow("SELECT COUNT(*) FROM " + quoteIdentifier(table) + " WHERE tenant_id = 1").Scan(&count); err != nil || count != 0 {
				t.Fatalf("tenant deletion no longer cascades: %d, %v", count, err)
			}
		})
	}
}

func TestDetachAccountForeignKeyRollsBackWithoutLosingRows(t *testing.T) {
	for _, legacy := range []int{0, 1} {
		for _, enabled := range []int{0, 1} {
			t.Run(fmt.Sprintf("legacy=%d/foreign_keys=%d", legacy, enabled), func(t *testing.T) {
				pool := legacyMembershipFixture(t, "", "")
				// The migration must not reuse or destroy an unrelated existing table.
				for _, statement := range []string{
					"CREATE TABLE tenant_landlord_access_account_port_upgrade (kept TEXT)",
					fmt.Sprintf("PRAGMA foreign_keys = %d", enabled),
					fmt.Sprintf("PRAGMA legacy_alter_table = %d", legacy),
				} {
					if _, err := pool.Exec(statement); err != nil {
						t.Fatal(err)
					}
				}
				if err := detachSQLiteAccountForeignKeys(t.Context(), pool, "tenant_landlord_access"); err == nil {
					t.Fatal("temporary-table collision was accepted")
				}
				var count int
				if err := pool.QueryRow("SELECT COUNT(*) FROM tenant_landlord_access").Scan(&count); err != nil || count != 2 {
					t.Fatalf("failed upgrade lost memberships: %d, %v", count, err)
				}
				if err := pool.QueryRow("PRAGMA foreign_keys").Scan(&count); err != nil || count != enabled {
					t.Fatalf("failed upgrade changed foreign-key setting: %d, %v", count, err)
				}
				if err := pool.QueryRow("PRAGMA legacy_alter_table").Scan(&count); err != nil || count != legacy {
					t.Fatalf("failed upgrade changed legacy alter setting: %d, %v", count, err)
				}
				if _, err := pool.Exec("PRAGMA foreign_keys = ON"); err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec("INSERT INTO tenant_landlord_access (tenant_id,user_id) VALUES (1,9001)"); err == nil {
					t.Fatal("failed upgrade changed the original account constraint")
				}
			})
		}
	}
}

func TestDetachRefusesUnrecognizedInlineAccountConstraint(t *testing.T) {
	pool := legacyMembershipFixture(t, "", " REFERENCES legacy_accounts(id) ON DELETE CASCADE")
	if err := detachSQLiteAccountForeignKeys(t.Context(), pool, "tenant_landlord_access"); err == nil {
		t.Fatal("unsupported schema was changed")
	}
	var count int
	if err := pool.QueryRow("SELECT COUNT(*) FROM tenant_landlord_access").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unsupported schema lost memberships: %d, %v", count, err)
	}
}

func TestDetachAccountCompositeForeignKeyPreservesTenantConstraint(t *testing.T) {
	pool, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "tenant.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA foreign_keys=ON",
		"CREATE TABLE tenants (id INTEGER PRIMARY KEY)",
		"CREATE TABLE independent_identities (tenant_id INTEGER,id INTEGER,PRIMARY KEY(tenant_id,id))",
		"CREATE TABLE member_workspace (tenant_id INTEGER,user_id INTEGER,app_key TEXT,PRIMARY KEY(tenant_id,user_id,app_key),FOREIGN KEY(tenant_id) REFERENCES tenants(id) ON DELETE CASCADE,FOREIGN KEY(tenant_id,user_id) REFERENCES independent_identities(tenant_id,id) ON DELETE CASCADE)",
		"INSERT INTO tenants VALUES(1)", "INSERT INTO independent_identities VALUES(1,41)", "INSERT INTO member_workspace VALUES(1,41,'notes')",
	} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := detachSQLiteAccountForeignKeys(t.Context(), pool, "member_workspace"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("DELETE FROM independent_identities"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow("SELECT COUNT(*) FROM member_workspace").Scan(&count); err != nil || count != 1 {
		t.Fatalf("preference lost=%d, %v", count, err)
	}
	if _, err := pool.Exec("INSERT INTO member_workspace VALUES(999,41,'bad')"); err == nil {
		t.Fatal("tenant constraint lost")
	}
	if _, err := pool.Exec("DELETE FROM tenants WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow("SELECT COUNT(*) FROM member_workspace").Scan(&count); err != nil || count != 0 {
		t.Fatalf("tenant cascade lost=%d, %v", count, err)
	}
}
