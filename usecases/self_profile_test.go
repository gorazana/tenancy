package usecases

import (
	"context"
	"errors"
	"testing"

	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type selfProfiles struct {
	read, saved uint
	profile     domain.Profile
}

func (p *selfProfiles) Profile(_ context.Context, id uint) (domain.Profile, error) {
	p.read = id
	return p.profile, nil
}
func (p *selfProfiles) SaveProfile(_ context.Context, id uint, in domain.Profile) (domain.Profile, error) {
	p.saved = id
	p.profile = in
	return in, nil
}

func TestSelfProfileRequiresResolvedTenant(t *testing.T) {
	p := &selfProfiles{}
	s := SelfProfile{Profiles: p}
	if _, err := s.Read(context.Background()); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("unscoped read: %v", err)
	}
	if _, err := s.Save(context.Background(), domain.Profile{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("unscoped save: %v", err)
	}
	if p.read != 0 || p.saved != 0 {
		t.Fatal("unscoped access reached storage")
	}
}

func TestSelfProfileUsesOnlyTheResolvedTenantAndAllowsEmptyDetails(t *testing.T) {
	p := &selfProfiles{profile: domain.Profile{Contact: "Previous contact"}}
	s := SelfProfile{Profiles: p}
	ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(7)), "tenant_store")
	if got, err := s.Read(ctx); err != nil || got.Contact != "Previous contact" || p.read != 7 {
		t.Fatalf("read: %#v, %v", got, err)
	}
	if got, err := s.Save(ctx, domain.Profile{}); err != nil || !got.Empty() || p.saved != 7 {
		t.Fatalf("optional save: %#v, %v", got, err)
	}
}
