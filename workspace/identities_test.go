package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gorazana/tenancy/domain"
)

type profiles map[uint]domain.Profile

func (p profiles) Profile(_ context.Context, id uint) (domain.Profile, error) {
	profile, ok := p[id]
	if !ok {
		return domain.Profile{}, errors.New("no profile")
	}
	return profile, nil
}

func identities(stored profiles, tenant *domain.Tenant) *Identities {
	return &Identities{profiles: stored, current: func(context.Context) (*domain.Tenant, bool) { return tenant, tenant != nil }}
}

func TestIdentitiesNameTheHostTenantAndVersionTheLogo(t *testing.T) {
	changed := time.Unix(1700000000, 0)
	tenant := &domain.Tenant{ID: 7, Name: "Northwind"}
	got, ok := identities(profiles{7: {LogoPath: "7-0123456789abcdef.png", UpdatedAt: &changed}}, tenant).Current(context.Background())
	if !ok || got.Name != "Northwind" || got.LogoURL != "/tenant-logo?v=1700000000" {
		t.Fatalf("identity = %+v, %v", got, ok)
	}
	// No logo, or an unreadable profile, still names the tenant.
	for _, stored := range []profiles{{7: {}}, {}} {
		if got, ok := identities(stored, tenant).Current(context.Background()); !ok || got.Name != "Northwind" || got.LogoURL != "" {
			t.Fatalf("identity without logo = %+v, %v", got, ok)
		}
	}
	// Landlord hosts have no tenant.
	if _, ok := identities(profiles{}, nil).Current(context.Background()); ok {
		t.Fatal("a landlord host reported a tenant identity")
	}
}
