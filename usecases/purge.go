package usecases

import (
	"context"
	"errors"
	"slices"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// PurgeStorage is the physical side of module:purge (storage.Manager).
type PurgeStorage interface {
	SharedConnection() string
	ModuleRows(ctx context.Context, connection string, tenantID uint, tables []string) (map[string]int64, error)
	PurgeModuleRows(ctx context.Context, connection string, tenantID uint, tables []string) (map[string]int64, error)
	DropModuleTables(ctx context.Context, connection string, tables, migrations []string) ([]string, map[string]int64, error)
	RetainedCopies(ctx context.Context, connection string) ([]string, error)
	// Engine opens the connection and reports its engine.
	Engine(connection string) (string, error)
}

// Purges implements the core TenantModulePurges port. Placements and
// operation locks stay in Tenancy; the caller (module:purge) supplies the
// other modules' per-organisation cleanup as a callback.
type Purges struct {
	Tenants contracts.Repository
	Locks   contracts.Locks
	Storage PurgeStorage
	// Recorded lists the connections of databases the platform created
	// (tenant_databases); Configured the static connection profiles. A
	// store no organisation uses now can still hold a module's tables:
	// an emptied isolated database, or a profile tenants moved away from.
	Recorded func(context.Context) ([]string, error)
	// Configured lists the static profiles that can be tenant stores. It is
	// asked each time and must name only stores that already exist: the
	// purge never creates a database, least of all in a dry run.
	Configured func() []string
}

var _ corecontracts.TenantModulePurges = Purges{}

// purgeBlock explains why an organisation cannot be purged now. A move in
// flight has rows in two stores and a restore holds half-written state;
// both must finish first, and the purge is then run again.
func purgeBlock(tenant *domain.Tenant) string {
	switch {
	case tenant.Status == domain.StatusMoving || tenant.PendingConnection != "":
		return "a database move is in progress; finish it with tenant:transfer and run the purge again"
	case tenant.CleanupConnection != "":
		return "a finished database move still has rows to clean up; finish it with tenant:transfer and run the purge again"
	}
	return ""
}

func (s Purges) validate(ctx context.Context, purge corecontracts.ModulePurge) error {
	if kernelscope.From(ctx).Tenant != 0 {
		return domain.ErrForbidden
	}
	if purge.Module == "" || s.Tenants == nil || s.Locks == nil || s.Storage == nil {
		return domain.ErrInvalid
	}
	return nil
}

// Inspect is the dry run. Table rows are counted without locks: a concurrent
// write can change a count, and Purge works again under each organisation's
// exclusive lock. each counts other modules' rows under the shared lock.
func (s Purges) Inspect(ctx context.Context, purge corecontracts.ModulePurge, each func(context.Context, uint) error) (corecontracts.TenantPurgeReport, error) {
	var report corecontracts.TenantPurgeReport
	if err := s.validate(ctx, purge); err != nil {
		return report, err
	}
	tenants, err := s.Tenants.List(ctx)
	if err != nil {
		return report, err
	}
	shared := s.Storage.SharedConnection()
	connections := []string{shared}
	for _, tenant := range tenants {
		entry := corecontracts.TenantPurgeTenant{TenantID: tenant.ID, Name: tenant.Name, Status: tenant.Status, Connection: tenant.Connection, Shared: tenant.Connection == shared, Blocked: purgeBlock(&tenant)}
		entry.Rows, entry.Failed = s.Storage.ModuleRows(ctx, tenant.Connection, tenant.ID, purge.TenantTables)
		if each != nil && entry.Blocked == "" && entry.Failed == nil {
			entry.Failed = s.inspectTenant(ctx, tenant.ID, each)
		}
		report.Tenants = append(report.Tenants, entry)
		if !slices.Contains(connections, tenant.Connection) {
			connections = append(connections, tenant.Connection)
		}
	}
	connections, report.Uninspected, err = s.otherStores(ctx, purge, connections, tenants, report.Tenants)
	if err != nil {
		return report, err
	}
	report.Stores = s.stores(ctx, purge, connections, nil)
	report.Complete = purgeComplete(report, purge)
	return report, nil
}

// otherStores adds the stores no organisation currently uses. A recorded
// database is a known tenant store: it is always included, and failing to
// open it fails the purge. A static profile is included when it holds a
// module table; one that cannot be opened is returned as uninspected and
// keeps the purge incomplete until the operator acknowledges it. Stores of a blocked or
// failed organisation, including the two ends of its move, are left alone.
func (s Purges) otherStores(ctx context.Context, purge corecontracts.ModulePurge, connections []string, tenants []domain.Tenant, entries []corecontracts.TenantPurgeTenant) ([]string, []string, error) {
	protected := map[string]bool{}
	for i, tenant := range tenants {
		if i < len(entries) && entries[i].Blocked == "" && entries[i].Failed == nil {
			continue
		}
		for _, name := range []string{tenant.Connection, tenant.PendingConnection, tenant.CleanupConnection} {
			protected[name] = true
		}
	}
	if s.Recorded != nil {
		recorded, err := s.Recorded(ctx)
		if err != nil {
			return connections, nil, err
		}
		for _, name := range recorded {
			if name != "" && !protected[name] && !slices.Contains(connections, name) {
				connections = append(connections, name)
			}
		}
	}
	var uninspected []string
	var configured []string
	if s.Configured != nil {
		configured = s.Configured()
	}
	for _, name := range configured {
		if name == "" || protected[name] || slices.Contains(connections, name) {
			continue
		}
		// Only a connection that cannot be opened is "uninspected". One
		// that opens and then fails is listed as a store, where its error
		// is recorded and always blocks completion.
		if _, err := s.Storage.Engine(name); err != nil {
			uninspected = append(uninspected, name)
			continue
		}
		if rows, err := s.Storage.ModuleRows(ctx, name, 0, purge.TenantTables); err != nil || len(rows) > 0 {
			connections = append(connections, name)
		}
	}
	return connections, uninspected, nil
}

// inspectTenant lets the caller read one organisation under its shared lock.
func (s Purges) inspectTenant(ctx context.Context, id uint, each func(context.Context, uint) error) error {
	ctx, release, err := s.Locks.Acquire(ctx, lockKey(id), false)
	if err != nil {
		return err
	}
	defer release()
	tenant, err := s.Tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	if purgeBlock(tenant) != "" {
		return domain.ErrBusy
	}
	return each(contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection), tenant.ID)
}

// stores describes each connection once. dropped carries Purge's results.
func (s Purges) stores(ctx context.Context, purge corecontracts.ModulePurge, connections []string, dropped map[string]corecontracts.TenantPurgeStore) []corecontracts.TenantPurgeStore {
	shared := s.Storage.SharedConnection()
	stores := make([]corecontracts.TenantPurgeStore, 0, len(connections))
	for _, connection := range connections {
		store := dropped[connection]
		store.Connection, store.Shared = connection, connection == shared
		rows, err := s.Storage.ModuleRows(ctx, connection, 0, purge.TenantTables)
		store.Rows = rows
		if err != nil {
			store.Failed = errors.Join(store.Failed, err)
		}
		if copies, err := s.Storage.RetainedCopies(ctx, connection); err != nil {
			store.Failed = errors.Join(store.Failed, err)
		} else {
			for _, name := range copies {
				if slices.Contains(purge.TenantTables, name) {
					store.Copies = append(store.Copies, name)
				}
			}
		}
		stores = append(stores, store)
	}
	return stores
}

// purgeComplete: nobody blocked or failed, no store holds a module table,
// and no candidate store went uninspected without the operator's say-so.
func purgeComplete(report corecontracts.TenantPurgeReport, purge corecontracts.ModulePurge) bool {
	for _, name := range report.Uninspected {
		if !slices.Contains(purge.AcceptUninspected, name) {
			return false
		}
	}
	for _, tenant := range report.Tenants {
		if tenant.Blocked != "" || tenant.Failed != nil {
			return false
		}
	}
	for _, store := range report.Stores {
		if store.Failed != nil || len(store.Rows) != 0 {
			return false
		}
	}
	return true
}

// Purge works one organisation at a time under its exclusive operation lock,
// then drops the tables of every store that no longer holds a row.
func (s Purges) Purge(ctx context.Context, purge corecontracts.ModulePurge, each func(context.Context, uint) error) (corecontracts.TenantPurgeReport, error) {
	var report corecontracts.TenantPurgeReport
	if err := s.validate(ctx, purge); err != nil {
		return report, err
	}
	tenants, err := s.Tenants.List(ctx)
	if err != nil {
		return report, err
	}
	shared := s.Storage.SharedConnection()
	connections := []string{shared}
	for _, listed := range tenants {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		entry := s.purgeTenant(ctx, purge, listed.ID, each)
		entry.Shared = entry.Connection == shared
		report.Tenants = append(report.Tenants, entry)
		// The store of a blocked or failed organisation keeps its tables: a
		// move or restore in flight still relies on them.
		if entry.Blocked == "" && entry.Failed == nil && !slices.Contains(connections, entry.Connection) {
			connections = append(connections, entry.Connection)
		}
	}
	connections, report.Uninspected, err = s.otherStores(ctx, purge, connections, tenants, report.Tenants)
	if err != nil {
		return report, err
	}
	dropped := map[string]corecontracts.TenantPurgeStore{}
	for _, connection := range connections {
		var store corecontracts.TenantPurgeStore
		store.Dropped, _, store.Failed = s.Storage.DropModuleTables(ctx, connection, purge.TenantTables, purge.TenantMigrations)
		dropped[connection] = store
	}
	report.Stores = s.stores(ctx, purge, connections, dropped)
	report.Complete = purgeComplete(report, purge)
	return report, nil
}

func (s Purges) purgeTenant(ctx context.Context, purge corecontracts.ModulePurge, id uint, each func(context.Context, uint) error) corecontracts.TenantPurgeTenant {
	entry := corecontracts.TenantPurgeTenant{TenantID: id}
	ctx, release, err := s.Locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		entry.Failed = err
		return entry
	}
	defer release()
	// Placement and status are read again under the lock.
	tenant, err := s.Tenants.Get(ctx, id)
	if err != nil {
		entry.Failed = err
		return entry
	}
	entry.Name, entry.Status, entry.Connection = tenant.Name, tenant.Status, tenant.Connection
	if err := checkRestore(ctx, s.Tenants, id); errors.Is(err, domain.ErrRestoreInProgress) {
		entry.Blocked = "a restore is in progress; finish or recover it and run the purge again"
		return entry
	} else if err != nil {
		entry.Failed = err
		return entry
	}
	if entry.Blocked = purgeBlock(tenant); entry.Blocked != "" {
		return entry
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	if each != nil {
		if err := each(scoped, tenant.ID); err != nil {
			entry.Failed = err
			return entry
		}
	}
	entry.Rows, entry.Failed = s.Storage.PurgeModuleRows(scoped, tenant.Connection, tenant.ID, purge.TenantTables)
	return entry
}
