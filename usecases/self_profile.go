package usecases

import (
	"context"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
)

// SelfProfile edits the current host's tenant metadata. No caller-supplied
// tenant ID is accepted; the trusted host scope fixes the owner of the profile.
type SelfProfile struct {
	Profiles interface {
		Profile(context.Context, uint) (domain.Profile, error)
		SaveProfile(context.Context, uint, domain.Profile) (domain.Profile, error)
	}
}

func (s SelfProfile) Read(ctx context.Context) (domain.Profile, error) {
	scope, ok := corecontracts.TenantScopeFrom(ctx)
	if !ok {
		return domain.Profile{}, domain.ErrForbidden
	}
	return s.Profiles.Profile(ctx, scope.TenantID)
}

func (s SelfProfile) Save(ctx context.Context, in domain.Profile) (domain.Profile, error) {
	scope, ok := corecontracts.TenantScopeFrom(ctx)
	if !ok {
		return in, domain.ErrForbidden
	}
	return s.Profiles.SaveProfile(ctx, scope.TenantID, in)
}
