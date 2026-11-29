package usecases

import (
	"context"
	"strings"
	"testing"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type namedTierRepository struct {
	contracts.AdministrationRepository
	tiers []domain.Tier
	locks *administrationLocks
}

func (r *namedTierRepository) Tiers(context.Context) ([]domain.Tier, error) { return r.tiers, nil }
func (r *namedTierRepository) SaveTier(_ context.Context, in contracts.TierInput) error {
	if r.locks.held != 1 || !r.locks.exclusive {
		panic("tier saved outside catalogue lock")
	}
	for i := range r.tiers {
		if r.tiers[i].Code == in.Code {
			r.tiers[i].Name = in.Name
			return nil
		}
	}
	r.tiers = append(r.tiers, domain.Tier{Code: in.Code, Name: in.Name, Description: in.Description, Active: in.Active})
	return nil
}

func TestNamedTiersCollideSafelyAndKeepCodeOnRename(t *testing.T) {
	locks := &administrationLocks{}
	repo := &namedTierRepository{locks: locks}
	admin := NewAdministration(repo, nil, locks)
	ctx := context.Background()
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		err := admin.CreateTier(ctx, TierInput{Name: "Équipe Premium", Active: true})
		if err != nil {
			t.Fatal(err)
		}
		code := repo.tiers[i].Code
		if !strings.HasPrefix(code, "equipe-premium-") || seen[code] || len(code) > 63 {
			t.Fatalf("generated code = %q", code)
		}
		if _, err := domain.NormalizeSlug(code); err != nil {
			t.Fatal(err)
		}
		seen[code] = true
	}
	first := repo.tiers[0].Code
	if err := admin.UpdateTier(ctx, TierInput{Code: first, Name: "Renamed"}); err != nil {
		t.Fatal(err)
	}
	if repo.tiers[0].Code != first || repo.tiers[0].Name != "Renamed" || locks.held != 0 {
		t.Fatalf("rename = %+v", repo.tiers)
	}
	if err := admin.CreateTier(ctx, TierInput{Name: "Another"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(repo.tiers[3].Code, "another-") {
		t.Fatalf("ordinary creation code = %q", repo.tiers[3].Code)
	}
}

func (r *namedTierRepository) DeleteTier(_ context.Context, code string) error {
	if r.locks.held != 1 || !r.locks.exclusive {
		panic("tier deleted outside catalogue lock")
	}
	for i, tier := range r.tiers {
		if tier.Code == code {
			r.tiers = append(r.tiers[:i], r.tiers[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func TestAutomaticTierCodeDoesNotReviveDeletedTierIdentity(t *testing.T) {
	locks := &administrationLocks{}
	repo := &namedTierRepository{locks: locks}
	admin := NewAdministration(repo, nil, locks)
	for _, name := range []string{"Basic", strings.Repeat("a", 200), "企業"} {
		if err := admin.CreateTier(t.Context(), TierInput{Name: name}); err != nil {
			t.Fatal(err)
		}
		old := repo.tiers[0].Code
		if err := admin.DeleteTier(t.Context(), old); err != nil {
			t.Fatal(err)
		}
		if err := admin.CreateTier(t.Context(), TierInput{Name: name}); err != nil {
			t.Fatal(err)
		}
		fresh := repo.tiers[0].Code
		if fresh == old || len(fresh) > 63 {
			t.Fatalf("recreated tier reused %q as %q", old, fresh)
		}
		if err := admin.DeleteTier(t.Context(), fresh); err != nil {
			t.Fatal(err)
		}
	}
}
