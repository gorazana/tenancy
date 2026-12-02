package repositories

import (
	"context"
	"strings"

	c "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/database/entities"
)

// HelpTenant selects the same first managed, unarchived tenant for all three
// onboarding checks. A platform operator association is not a sign-in owner.
func HelpTenant(ctx context.Context, operator uint) (uint, error) {
	var rows []entities.Tenant
	err := facades.Orm().WithContext(ctx).Query().Model(&entities.Tenant{}).
		WhereNull("archived_at").Where("EXISTS (SELECT 1 FROM tenant_landlord_access a WHERE a.tenant_id = tenants.id AND a.user_id = ?)", operator).
		Order("id ASC").Limit(1).Find(&rows)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].ID, nil
}
func HelpDomain(ctx context.Context, tenant uint) (bool, error) {
	n, err := facades.Orm().WithContext(ctx).Query().Model(&entities.Domain{}).Where("tenant_id = ?", tenant).Count()
	return n > 0, err
}
func HelpTier(ctx context.Context) (bool, error) {
	n, err := facades.Orm().WithContext(ctx).Query().Model(&entities.Tier{}).Where("active = ?", true).Count()
	return n > 0, err
}

// HelpBranding returns only a boolean for the trusted current tenant. No
// platform record, ID, logo reference or administration URL leaves this owner.
func HelpBranding(ctx context.Context) (bool, error) {
	scope := kernelscope.From(ctx)
	if scope.Tenant == 0 {
		return false, c.ErrTenantUnavailable
	}
	var tenants []entities.Tenant
	if err := facades.Orm().WithContext(ctx).Query().Model(&entities.Tenant{}).Where("id = ?", uint(scope.Tenant)).WhereNull("archived_at").Limit(1).Find(&tenants); err != nil {
		return false, err
	}
	if len(tenants) != 1 || strings.TrimSpace(tenants[0].Name) == "" {
		return false, nil
	}
	var profiles []entities.Profile
	if err := facades.Orm().WithContext(ctx).Query().Model(&entities.Profile{}).Where("tenant_id = ?", uint(scope.Tenant)).Limit(1).Find(&profiles); err != nil {
		return false, err
	}
	return len(profiles) == 1 && strings.TrimSpace(profiles[0].LogoPath) != "", nil
}
