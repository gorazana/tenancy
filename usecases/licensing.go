package usecases

import (
	"context"
	"errors"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Licensing implements the core TenantLicensing port over the landlord
// administration use case, so tier validation, locks and audit stay here.
type Licensing struct {
	Admin *Administration
}

var _ tenancycontracts.TenantLicensing = Licensing{}

func (l Licensing) Tiers(ctx context.Context) ([]tenancycontracts.LicensingTier, error) {
	tiers, err := l.Admin.Tiers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]tenancycontracts.LicensingTier, 0, len(tiers))
	for _, t := range tiers {
		out = append(out, tenancycontracts.LicensingTier{Code: t.Code, Name: t.Name, Active: t.Active})
	}
	return out, nil
}

func (l Licensing) Licence(ctx context.Context, tenantID uint) (tenancycontracts.TenantLicence, error) {
	found, err := l.Licences(ctx, []uint{tenantID})
	if err != nil {
		return tenancycontracts.TenantLicence{}, err
	}
	licence, ok := found[tenantID]
	if !ok {
		return tenancycontracts.TenantLicence{}, domain.ErrNotFound
	}
	return licence, nil
}

// Licences reads several tenants' licences at once (the tenant rows only), so
// landlord lists and entitlement checks do not read each tenant's full
// details (PERF-F7). Unknown IDs are absent.
func (l Licensing) Licences(ctx context.Context, tenantIDs []uint) (map[uint]tenancycontracts.TenantLicence, error) {
	found, err := l.Admin.Summaries(ctx, tenantIDs, false)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]tenancycontracts.TenantLicence, len(found))
	for id, details := range found {
		t := details.Tenant
		out[id] = tenancycontracts.TenantLicence{TenantID: t.ID, Name: t.Name, Slug: t.Slug, Status: t.Status, TierCode: t.TierCode,
			Licence: t.LicenseStatus, StartsAt: t.LicenseStartsAt, EndsAt: t.LicenseEndsAt}
	}
	return out, nil
}

// ApplyLicence changes only the tier, licence status and window; name and
// slug are kept. Invalid input reports ErrLicensingInvalid.
func (l Licensing) ApplyLicence(ctx context.Context, tenantID uint, change tenancycontracts.LicenceChange) error {
	details, err := l.Admin.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	t := details.Tenant
	err = l.Admin.Update(ctx, tenantID, TenantInput{Name: t.Name, Slug: t.Slug, TierCode: change.TierCode, LicenseStatus: change.Licence,
		LicenseStartsAt: change.StartsAt, LicenseEndsAt: change.EndsAt})
	if errors.Is(err, domain.ErrInvalid) {
		return tenancycontracts.ErrLicensingInvalid
	}
	return err
}
