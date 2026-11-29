package providers

import (
	"context"
	c "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/database/repositories"
)

func helpTenant(ctx context.Context, a c.HelpActor) (bool, error) {
	id, err := repositories.HelpTenant(ctx, a.UserID())
	return id != 0, err
}
func helpDomain(ctx context.Context, a c.HelpActor) (bool, error) {
	id, err := repositories.HelpTenant(ctx, a.UserID())
	if err != nil || id == 0 {
		return false, err
	}
	return repositories.HelpDomain(ctx, id)
}
func helpTier(ctx context.Context, _ c.HelpActor) (bool, error) { return repositories.HelpTier(ctx) }
func helpBranding(ctx context.Context, _ c.HelpActor) (bool, error) {
	return repositories.HelpBranding(ctx)
}
func helpOwner(ctx context.Context, a c.HelpActor) (bool, error) {
	id, err := repositories.HelpTenant(ctx, a.UserID())
	if err != nil || id == 0 {
		return false, err
	}
	operations, err := facades.Resolve[c.TenantOperations](c.TenantOperationsBinding)
	if err != nil {
		return false, err
	}
	owners, err := facades.Resolve[c.HelpTenantOwnerStatus](c.HelpTenantOwnerStatusBinding)
	if err != nil {
		return false, err
	}
	scoped, release, err := operations.EnterTenant(ctx, id)
	if err != nil {
		return false, err
	}
	defer release()
	return owners.HasOwner(scoped, a)
}
