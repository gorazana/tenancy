package storage

import (
	"context"
	"testing"

	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

func TestTenantDatabaseRequiresKernelTenantAndSelectedStore(t *testing.T) {
	f := newFixture(t)
	put(t, f.manager, 7, "shared", "notes", map[string]any{"id": 1, "value": "original"})
	put(t, f.manager, 7, "isolated", "notes", map[string]any{"id": 1, "value": "restored"})
	for _, test := range []struct{ store, want string }{{"shared", "original"}, {"isolated", "restored"}} {
		ctx := contracts.WithStore(scope.WithTenant(t.Context(), 7), test.store)
		db, err := f.manager.TenantDatabase(ctx)
		if err != nil {
			t.Fatalf("select %s: %v", test.store, err)
		}
		if db.TenantID != 7 || db.Connection != test.store {
			t.Fatalf("selected authority/store = %d/%s", db.TenantID, db.Connection)
		}
		var value string
		if err := db.DB.QueryRowContext(ctx, "SELECT value FROM notes WHERE tenant_id = ? AND id = ?", db.TenantID, 1).Scan(&value); err != nil || value != test.want {
			t.Errorf("%s query = %q, %v; want %q", test.store, value, err, test.want)
		}
	}
	for _, ctx := range []context.Context{
		t.Context(),
		scope.WithTenant(t.Context(), 7),
		contracts.WithStore(t.Context(), "shared"),
		contracts.WithStore(scope.WithTenant(t.Context(), 7), "file:/arbitrary/database"),
		contracts.WithStore(scope.WithTenant(t.Context(), 7), "unregistered"),
	} {
		if _, err := f.manager.TenantDatabase(ctx); err == nil {
			t.Error("database accepted an absent tenant or unresolved/unregistered store")
		}
	}
}
