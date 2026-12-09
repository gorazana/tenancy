package usecases

import (
	"context"
	"time"

	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// URLs resolves a public tenant origin for scoped requests and background jobs.
// The caller already holds the tenant operation lock through its trusted scope.
type URLs struct {
	tenants contracts.AdministrationRepository
	origin  domain.PublicOrigin
}

var _ contracts.TenantURLs = (*URLs)(nil)

// NewURLs takes trusted application configuration, never an incoming Host or
// forwarded header. Navigation and external delivery share PublicOrigin's
// explicit public ports and narrowly local development fallback.
func NewURLs(tenants contracts.AdministrationRepository, config domain.PublicOriginConfig) *URLs {
	return &URLs{tenants: tenants, origin: domain.NewPublicOrigin(config)}
}

// URL only accepts a root-relative application path. The canonical hostname is
// the tenant's primary domain (domain.CanonicalHost falls back to the first
// normalized domain in lexical order only when none is flagged). Domain
// changes therefore take effect at resolution time, while the tenant
// operation lock is held.
func (s *URLs) URL(ctx context.Context, path string) (string, error) {
	if !domain.ValidTenantPath(path) {
		return "", domain.ErrInvalid
	}
	scope := kernelscope.From(ctx)
	store, selected := contracts.Store(ctx)
	if scope.Tenant == 0 || !selected || s == nil || s.tenants == nil || !s.origin.Valid() {
		return "", urlUnavailable()
	}
	details, err := s.tenants.TenantDetails(ctx, uint(scope.Tenant))
	if err != nil || details.Tenant.ID != uint(scope.Tenant) || details.Tenant.Connection != store || details.Tenant.CheckAccessAt(time.Now().UTC()) != nil {
		return "", urlUnavailable()
	}
	host, ok := domain.CanonicalHost(details.Domains)
	if !ok {
		return "", urlUnavailable()
	}
	return s.origin.URL(host, path)
}

// urlUnavailable refuses a URL for a context without an entered, usable
// tenant or a tenant without a domain; callers fail closed.
func urlUnavailable() error {
	return errs.New(errs.Unavailable, "tenancy.urls.unavailable", "core.errors.unavailable")
}
