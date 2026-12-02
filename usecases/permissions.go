package usecases

import (
	"context"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Permissions installs every registered tenant permission catalogue in a
// tenant's store through the core TenantPermissionInstaller (Access binds
// it; Tenancy imports no Access code). Installing is idempotent and never
// removes a grant. Licensing stays separate: a disabled module's
// permissions are installed but its abilities still deny.
type Permissions struct {
	tenants   contracts.Repository
	locks     contracts.Locks
	installer corecontracts.TenantPermissionInstaller
}

func NewPermissions(tenants contracts.Repository, locks contracts.Locks, installer corecontracts.TenantPermissionInstaller) *Permissions {
	return &Permissions{tenants: tenants, locks: locks, installer: installer}
}

// Execute installs every catalogue in one tenant under its operation lock.
// grantOwner adds them to the tenant's provisioned owner role (if any).
func (a *Permissions) Execute(ctx context.Context, id uint, grantOwner bool) (int, error) {
	if a == nil || a.installer == nil {
		return 0, nil
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return 0, err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	return a.locked(ctx, tenant, grantOwner)
}

// locked installs for a tenant whose operation lock the caller holds.
func (a *Permissions) locked(ctx context.Context, tenant *domain.Tenant, grantOwner bool) (int, error) {
	if a == nil || a.installer == nil {
		return 0, nil
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" {
		return 0, domain.ErrBusy
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	return a.installer.InstallRegistered(scoped, grantOwner)
}

// TenantPermissionsResult is one tenant's outcome of All.
type TenantPermissionsResult struct {
	Tenant domain.Tenant
	Added  int
}

// All installs every catalogue in every tenant, archived ones included (as
// tenant:migrate --all migrates them), stopping at the first failure.
func (a *Permissions) All(ctx context.Context, grantOwner bool) ([]TenantPermissionsResult, error) {
	tenants, err := a.tenants.List(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]TenantPermissionsResult, 0, len(tenants))
	for _, tenant := range tenants {
		added, err := a.Execute(ctx, tenant.ID, grantOwner)
		if err != nil {
			return results, err
		}
		results = append(results, TenantPermissionsResult{Tenant: tenant, Added: added})
	}
	return results, nil
}
