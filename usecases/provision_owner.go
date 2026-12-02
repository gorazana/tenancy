package usecases

import (
	"context"
	"fmt"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// ProvisionOwner coordinates an explicit landlord onboarding request with auth.
// It never imports auth implementations or copies a landlord identity.
type ProvisionOwner struct {
	tenants     contracts.Repository
	storage     contracts.Storage
	locks       contracts.Locks
	accounts    corecontracts.TenantAccounts
	permissions *Permissions
}

func NewProvisionOwner(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks, accounts corecontracts.TenantAccounts) *ProvisionOwner {
	return &ProvisionOwner{tenants: tenants, storage: storage, locks: locks, accounts: accounts}
}

// SetPermissions grants the new owner every registered tenant permission
// catalogue, installing them first (UX-01).
func (a *ProvisionOwner) SetPermissions(permissions *Permissions) { a.permissions = permissions }

// Execute creates the owner. The operator never chooses the password
// (PWD-01): Access generates a temporary one, returned once for the operator
// to share; the owner must replace it when they first sign in.
func (a *ProvisionOwner) Execute(ctx context.Context, id uint, input corecontracts.TenantOwnerInput) (uint, string, error) {
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return 0, "", err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return 0, "", err
	}
	// The platform-site tenant has no tenant accounts: landlord operators
	// edit its site under cms.platform_sites.manage (CMS-PLAT-01).
	if tenant.PlatformSite() {
		return 0, "", domain.ErrPlatformSite
	}
	if err = tenant.CheckAccessAt(time.Now()); err != nil {
		return 0, "", err
	}
	if err = a.storage.Migrate(ctx, tenant.Connection); err != nil {
		return 0, "", err
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	owner, temporary, err := a.accounts.ProvisionOwner(scoped, input)
	if err != nil {
		return owner, "", err
	}
	if _, err = a.permissions.locked(ctx, tenant, true); err != nil {
		return owner, temporary, fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	return owner, temporary, nil
}

// ResetPassword gives the tenant's owner a new temporary password under the
// tenant's exclusive operation lock. The owner's sessions end.
func (a *ProvisionOwner) ResetPassword(ctx context.Context, id uint) (string, error) {
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return "", err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if tenant.PlatformSite() {
		return "", domain.ErrPlatformSite
	}
	if err = tenant.CheckAccessAt(time.Now()); err != nil {
		return "", err
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	return a.accounts.ResetOwnerPassword(scoped)
}

// Owner describes the tenant's owner under the shared operation lock. A
// tenant that cannot be entered (suspended, outside its licence, moving)
// reports no owner and the error.
func (a *ProvisionOwner) Owner(ctx context.Context, id uint) (corecontracts.TenantOwnerSummary, bool, error) {
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), false)
	if err != nil {
		return corecontracts.TenantOwnerSummary{}, false, err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return corecontracts.TenantOwnerSummary{}, false, err
	}
	if err = tenant.CheckAccessAt(time.Now()); err != nil {
		return corecontracts.TenantOwnerSummary{}, false, err
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	return a.accounts.Owner(scoped)
}
