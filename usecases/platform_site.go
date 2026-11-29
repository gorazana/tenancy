package usecases

import (
	"context"
	"errors"
	"fmt"

	corecontracts "github.com/gorazana/core/contracts"
	coredomain "github.com/gorazana/core/domain"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// PlatformSiteSlug is the reserved tenant's identifier; a numbered suffix
// is used when an ordinary tenant already holds it.
const PlatformSiteSlug = "platform-site"

// platformSiteLock serializes setting up the reserved tenant.
const platformSiteLock = "tenancy:platform-site"

// PlatformSite implements corecontracts.PlatformSiteTenants: the reserved
// internal tenant that holds the landlord's public site (CMS-PLAT-01). It is
// created through the same administration path as any tenant (shared store,
// migrated, permission catalogues installed) and marked with
// domain.PurposePlatformSite in the landlord tenants table.
type PlatformSite struct {
	admin      *Administration
	purposes   contracts.PurposeTenants
	operations *Operations
}

var _ corecontracts.PlatformSiteTenants = (*PlatformSite)(nil)

func NewPlatformSite(admin *Administration, purposes contracts.PurposeTenants, operations *Operations) *PlatformSite {
	return &PlatformSite{admin: admin, purposes: purposes, operations: operations}
}

// PlatformSiteTenant returns the reserved tenant's ID, or 0 when none exists.
func (p *PlatformSite) PlatformSiteTenant(ctx context.Context) (uint, error) {
	tenant, err := p.purposes.TenantWithPurpose(ctx, domain.PurposePlatformSite)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return tenant.ID, nil
}

// EnsurePlatformSiteTenant creates the reserved tenant once and returns its
// ID. An existing one is migrated again (idempotent) and returned unchanged.
func (p *PlatformSite) EnsurePlatformSiteTenant(ctx context.Context, operatorID uint, name string) (uint, error) {
	if operatorID == 0 {
		return 0, domain.ErrInvalid
	}
	ctx, release, err := p.admin.locks.Acquire(ctx, platformSiteLock, true)
	if err != nil {
		return 0, err
	}
	defer release()
	return p.ensure(ctx, operatorID, name)
}

// SetUpPlatformSite ensures the reserved tenant, enters it and runs setUp
// in its scope, all under the exclusive set-up lock, so concurrent set-ups
// (two operators, two tabs) run one after another and each sees what the
// previous one created (R3-REVIEW). Permissions not installed is only a
// warning: setUp still runs and the warning is returned with the ID. Any
// other failure stops before or inside setUp and is returned.
func (p *PlatformSite) SetUpPlatformSite(ctx context.Context, operatorID uint, name string, setUp func(scoped context.Context) error) (uint, error) {
	if operatorID == 0 || setUp == nil || p.operations == nil {
		return 0, domain.ErrInvalid
	}
	ctx, release, err := p.admin.locks.Acquire(ctx, platformSiteLock, true)
	if err != nil {
		return 0, err
	}
	defer release()
	id, warning := p.ensure(ctx, operatorID, name)
	if id == 0 || (warning != nil && !errors.Is(warning, ErrPermissionsNotInstalled)) {
		return id, warning
	}
	scoped, leave, err := p.operations.EnterTenant(ctx, id)
	if err != nil {
		return id, err
	}
	defer leave()
	if err := setUp(scoped); err != nil {
		return id, err
	}
	return id, warning
}

// ensure runs under platformSiteLock (ctx carries it).
func (p *PlatformSite) ensure(ctx context.Context, operatorID uint, name string) (uint, error) {
	name = coredomain.CleanName(name)
	if name == "" || len(name) > 200 {
		name = "Platform site"
	}
	existing, err := p.purposes.TenantWithPurpose(ctx, domain.PurposePlatformSite)
	if err == nil {
		return existing.ID, p.migrate(ctx, existing.ID)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return 0, err
	}
	var tenant *domain.Tenant
	for attempt := 1; attempt <= 20; attempt++ {
		slug := PlatformSiteSlug
		if attempt > 1 {
			slug = fmt.Sprintf("%s-%d", PlatformSiteSlug, attempt)
		}
		tenant, err = p.admin.Create(ctx, TenantInput{Name: name, Slug: slug, OwnerID: operatorID, LicenseStatus: domain.LicenseActive, Purpose: domain.PurposePlatformSite})
		if !errors.Is(err, domain.ErrConflict) || tenant != nil {
			break
		}
		// A concurrent process may have created it: the unique purpose
		// index refuses a second one.
		if current, findErr := p.purposes.TenantWithPurpose(ctx, domain.PurposePlatformSite); findErr == nil {
			return current.ID, nil
		}
	}
	if tenant == nil {
		if err == nil {
			err = domain.ErrConflict
		}
		return 0, err
	}
	// The tenant exists; a permissions warning is reported but the site
	// can still be set up (tenant:permissions installs them later).
	return tenant.ID, err
}

// migrate migrates an existing reserved tenant's store under the tenant's
// exclusive operation lock, like Migrate.Execute: a tenant that is moving or
// awaiting cleanup is busy, and its connection is read under the lock.
func (p *PlatformSite) migrate(ctx context.Context, id uint) error {
	ctx, release, err := p.admin.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return err
	}
	defer release()
	tenant, err := p.admin.manage.tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != "" {
		return domain.ErrBusy
	}
	return p.admin.manage.storage.Migrate(ctx, tenant.Connection)
}
