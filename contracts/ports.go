// ports.go: licensing, tenant URLs, the platform site and the tenant directory.
//
// These ports moved from core's root contracts package with step 15
// (ADR-23 R45, R49). Binding names are unchanged; a consumer that needs one
// declares its own interface (consumer owns the interface).
package contracts

import (
	"context"
	"errors"
	"time"
)

// TenantLicensingBinding resolves TenantLicensing. The tenancy module binds it.
const TenantLicensingBinding = "tenancy.licensing"

// Licence statuses understood by Tenancy.
const (
	LicenceActive    = "active"
	LicenceTrial     = "trial"
	LicenceSuspended = "suspended"
	LicenceExpired   = "expired"
)

// LicensingTier is a tier a commercial plan may grant.
type LicensingTier struct {
	Code   string
	Name   string
	Active bool
}

// TenantLicence is a tenant's current tier and licence window ([start,end)).
type TenantLicence struct {
	TenantID uint
	Name     string
	Slug     string
	Status   string // tenant status: active, suspended, moving, archived
	TierCode string
	Licence  string
	StartsAt *time.Time
	EndsAt   *time.Time
}

// LicenceChange replaces a tenant's tier, licence status and window.
type LicenceChange struct {
	TierCode string
	Licence  string
	StartsAt *time.Time
	EndsAt   *time.Time
}

// ErrLicensingInvalid reports an unknown tier, status or an empty window.
var ErrLicensingInvalid = errors.New("invalid licence change")

// TenantLicensing lets a commercial module (Billing) read tiers and move a
// tenant's licence window without importing Tenancy. Tenancy keeps enforcing
// the window; it is the only entitlement engine. Tenant IDs come from
// trusted records, never from request input.
type TenantLicensing interface {
	Tiers(ctx context.Context) ([]LicensingTier, error)
	Licence(ctx context.Context, tenantID uint) (TenantLicence, error)
	// Licences reads several tenants' licences in a fixed number of
	// statements; unknown IDs are absent from the map.
	Licences(ctx context.Context, tenantIDs []uint) (map[uint]TenantLicence, error)
	ApplyLicence(ctx context.Context, tenantID uint, change LicenceChange) error
}

const TenantURLsBinding = "tenancy.urls"

// TenantURLs builds an absolute URL on the tenant's primary domain in
// the trusted context (request or background job). Implementations recheck
// tenant availability and reject contexts without a resolved scope, unsafe
// paths and tenants without a domain. Callers never supply a tenant ID or
// host; an HTTP request Host is not an origin authority for background work.
// The capability is optional: callers must fail closed rather than substitute
// the landlord origin for a tenant link.
type TenantURLs interface {
	URL(ctx context.Context, path string) (string, error)
}

// PlatformSiteTenantsBinding resolves PlatformSiteTenants. The tenancy
// module binds it.
const PlatformSiteTenantsBinding = "tenancy.platform_site"

// PlatformSiteTenants manages the one reserved internal tenant whose content
// the landlord hosts serve as the platform's public site (CMS-PLAT-01). The
// tenant has no domains or tenant owner, cannot be archived, suspended or
// given licence terms that end its access, and is left out of tenant totals. Callers authorize the landlord operator first.
type PlatformSiteTenants interface {
	// PlatformSiteTenant returns the reserved tenant's ID, or 0 when none
	// has been set up.
	PlatformSiteTenant(ctx context.Context) (uint, error)
	// EnsurePlatformSiteTenant creates the reserved tenant once (later calls
	// return the same ID), migrates its store and installs the registered
	// tenant permission catalogues. operatorID is the landlord operator
	// recorded with central access to it; name is its display name. A
	// non-zero ID with an error means the tenant exists but a follow-up step
	// (such as installing permissions) failed; callers may continue.
	EnsurePlatformSiteTenant(ctx context.Context, operatorID uint, name string) (uint, error)
	// SetUpPlatformSite ensures the reserved tenant like
	// EnsurePlatformSiteTenant, enters it and runs setUp with the tenant's
	// scope, holding one exclusive set-up lock throughout so concurrent
	// set-ups run one after another. setUp's error is returned. A non-zero
	// ID with an error after setUp succeeded is a warning (permissions not
	// installed); callers may continue.
	SetUpPlatformSite(ctx context.Context, operatorID uint, name string, setUp func(scoped context.Context) error) (uint, error)
}

// TenantDirectoryBinding resolves TenantDirectory. The tenancy module binds it.
const TenantDirectoryBinding = "tenancy.directory"

// TenantSummary is a tenant's name, status and exact domains.
type TenantSummary struct {
	ID      uint
	Name    string
	Status  string // active, suspended, moving, archived
	Domains []string
}

// TenantDirectory lets landlord features name tenants and reach their hosts
// without importing Tenancy. Callers authorize the landlord operation first;
// tenant IDs come from trusted records or operator choices, never from a
// tenant request.
type TenantDirectory interface {
	Tenant(ctx context.Context, id uint) (TenantSummary, error)
	// Tenants names several tenants in a fixed number of statements, for
	// landlord lists; unknown IDs are absent from the map.
	Tenants(ctx context.Context, ids []uint) (map[uint]TenantSummary, error)
	// Search lists tenants that are not archived, by name or slug.
	Search(ctx context.Context, query string, limit int) ([]TenantSummary, error)
}
