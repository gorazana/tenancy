package usecases

import (
	"context"

	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Permissions syncs every installed module's declared permissions into a
// tenant's catalogue (core authz.SyncCatalogues in the tenant's scope, ADR-23
// R42). Syncing is idempotent and never removes a permission or a grant.
// Licensing stays separate: a disabled module's permissions are synced but
// its abilities still deny.
type Permissions struct {
	tenants contracts.Repository
	locks   contracts.Locks
	sync    func(context.Context) error
}

// NewPermissions takes the catalogue sync to run in a tenant's scope; a nil
// sync syncs nothing.
func NewPermissions(tenants contracts.Repository, locks contracts.Locks, sync func(context.Context) error) *Permissions {
	return &Permissions{tenants: tenants, locks: locks, sync: sync}
}

// Execute syncs one tenant's catalogue under its operation lock.
func (a *Permissions) Execute(ctx context.Context, id uint) error {
	if a == nil || a.sync == nil {
		return nil
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	return a.locked(ctx, tenant)
}

// locked syncs for a tenant whose operation lock the caller holds.
func (a *Permissions) locked(ctx context.Context, tenant *domain.Tenant) error {
	if a == nil || a.sync == nil {
		return nil
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" {
		return domain.ErrBusy
	}
	return a.sync(tenantScope(ctx, tenant))
}

// All syncs every tenant, archived ones included (as tenant:migrate --all
// migrates them), stopping at the first failure. It returns the tenants
// synced so far.
func (a *Permissions) All(ctx context.Context) ([]domain.Tenant, error) {
	tenants, err := a.tenants.List(ctx)
	if err != nil {
		return nil, err
	}
	synced := make([]domain.Tenant, 0, len(tenants))
	for _, tenant := range tenants {
		if err := a.Execute(ctx, tenant.ID); err != nil {
			return synced, err
		}
		synced = append(synced, tenant)
	}
	return synced, nil
}

// tenantScope enters tenant's scope and store for work under its lock.
func tenantScope(ctx context.Context, tenant *domain.Tenant) context.Context {
	return contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
}
