package usecases

import (
	"context"
	"fmt"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

func (a *ProvisionOwner) InvitationsAvailable(ctx context.Context) bool {
	invites, ok := a.accounts.(corecontracts.TenantOwnerInvitations)
	return ok && invites.InvitationsAvailable(ctx)
}

// Invite creates an invited owner or resends their pending invitation. The
// same platform authorization, tenant checks and exclusive lock as password
// provisioning apply. Access owns every account and invitation operation.
func (a *ProvisionOwner) Invite(ctx context.Context, id uint, input corecontracts.TenantOwnerInput) (uint, error) {
	invites, ok := a.accounts.(corecontracts.TenantOwnerInvitations)
	if !ok || !invites.InvitationsAvailable(ctx) {
		return 0, corecontracts.ErrMailDeliveryUnavailable
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return 0, err
	}
	defer release()
	if err := checkRestore(ctx, a.tenants, id); err != nil {
		return 0, err
	}
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	if tenant.PlatformSite() {
		return 0, domain.ErrPlatformSite
	}
	if err := tenant.CheckAccessAt(time.Now()); err != nil {
		return 0, err
	}
	if err := a.storage.Migrate(ctx, tenant.Connection); err != nil {
		return 0, err
	}
	scoped := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	owner, err := invites.InviteOwner(scoped, corecontracts.TenantOwnerInput{Name: input.Name, Email: input.Email})
	if err != nil {
		return owner, err
	}
	if _, err := a.permissions.locked(ctx, tenant, true); err != nil {
		return owner, fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	return owner, nil
}
