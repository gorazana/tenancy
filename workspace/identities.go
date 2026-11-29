package workspace

import (
	"context"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/middleware"
)

// ProfileReader reads a tenant's stored profile (Administration.Profile).
type ProfileReader interface {
	Profile(ctx context.Context, id uint) (domain.Profile, error)
}

// Identities implements core TenantIdentities: the tenant that the Domains
// middleware resolved for the request host, named on public and sign-in
// pages. Landlord hosts have no tenant and report false.
type Identities struct {
	profiles ProfileReader
	// current reads the tenant the Domains middleware installed.
	current func(context.Context) (*domain.Tenant, bool)
}

var _ corecontracts.TenantIdentities = (*Identities)(nil)

func NewIdentities(profiles ProfileReader) *Identities {
	return &Identities{profiles: profiles, current: middleware.Current}
}

// Current names the host's tenant; the logo URL is versioned by the
// profile's last change so a replaced logo is fetched again.
func (i *Identities) Current(ctx context.Context) (corecontracts.TenantIdentity, bool) {
	tenant, ok := i.current(ctx)
	if !ok || tenant == nil || tenant.Name == "" {
		return corecontracts.TenantIdentity{}, false
	}
	out := corecontracts.TenantIdentity{Name: tenant.Name}
	if i.profiles == nil {
		return out, true
	}
	profile, err := i.profiles.Profile(ctx, tenant.ID)
	if err != nil || !profile.HasLogo() {
		return out, true
	}
	out.LogoURL = profile.HostLogoURL()
	return out, true
}
