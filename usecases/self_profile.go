package usecases

import (
	"context"

	kernelscope "github.com/gorazana/core/kernel/scope"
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
	scope := kernelscope.From(ctx)
	if scope.Tenant == 0 {
		return domain.Profile{}, domain.ErrForbidden
	}
	return s.Profiles.Profile(ctx, uint(scope.Tenant))
}

func (s SelfProfile) Save(ctx context.Context, in domain.Profile) (domain.Profile, error) {
	scope := kernelscope.From(ctx)
	if scope.Tenant == 0 {
		return in, domain.ErrForbidden
	}
	return s.Profiles.SaveProfile(ctx, uint(scope.Tenant), in)
}
