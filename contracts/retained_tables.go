// retained_tables.go: the retained-table inspection Tenancy runs for catalogue tooling.
//
// These ports moved from core's root contracts package with step 15
// (ADR-23 R45, R49). Binding names are unchanged; a consumer that needs one
// declares its own interface (consumer owns the interface).
package contracts

import "context"

// RetainedTableInspector is the Tenancy-owned read-only diagnostic port used by
// catalogue tooling. It is injected into a dedicated diagnostic composition;
// resolving it must not require normal module boot or tenant operation locks.
// It inspects tables independently of the active migration registry.
// Inspection must not change database data or schema, or create missing
// databases or their parent directories. Normal engine coordination remains
// enabled: SQLite WAL readers may create or update shared-memory sidecars.
type RetainedTableInspector interface {
	InspectRetainedTables(context.Context, RetainedTableRequest) ([]RetainedTableResult, error)
}

// RetainedTableRequest contains logical, unprefixed table names. The caller
// keeps the association between these names and retired module records.
//
// TenantMigrations are migration signatures to look up in each tenant store's
// core_scoped_migrations table. A store that records a retired module's migration
// held its tables once, so the module's tables missing there are lost data
// even when none of them remains (owner decision P5).
type RetainedTableRequest struct {
	Landlord         []string
	Tenant           []string
	TenantMigrations []string
}

// RetainedTableResult describes one scope and observed placement. Scope is
// landlord or tenant; Placement is landlord, shared, current, pending or cleanup.
// TenantID is zero for landlord and configured shared-store results. Archived
// tenants and every nonempty transfer placement remain part of the inspection.
// Connection is a safe configured name, never a DSN or credential.
//
// A non-nil Err means the store could not be inspected: Present, Missing and
// Recorded must then be empty. The method-level error indicates incomplete enumeration,
// cancellation or an invalid request; callers must still retain partial results.
// Successful observations are not a globally stable snapshot of tenant moves.
type RetainedTableResult struct {
	Scope        string
	Connection   string
	TenantID     uint
	TenantStatus string
	Placement    string
	Present      []string
	Missing      []string
	// Recorded lists the requested tenant migration signatures the store's
	// core_scoped_migrations table holds. Always empty for landlord results.
	Recorded []string
	Err      error
}
