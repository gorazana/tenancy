package scoped

import (
	"context"

	"github.com/goravel/framework/contracts/database/schema"
)

// DropTenantMigrations removes Tenancy's former scoped-migration history
// (tenant_migrations): core records applied scoped migrations in each store's
// core_scoped_migrations since step 15 (ADR-23 R48), whose first run re-runs
// every re-runnable Up. Registered last among Tenancy's scoped migrations;
// re-runnable.
func DropTenantMigrations(_ context.Context, s schema.Schema) error {
	return s.DropIfExists("tenant_migrations")
}
