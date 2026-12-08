package usecases

import (
	"context"
	"fmt"
	"testing"

	"github.com/gorazana/core/kernel/errs"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// listingRepository lists synthetic tenants; with keyset it also pages them.
type listingRepository struct {
	contracts.Repository
	tenants  []domain.Tenant
	listings int
}

func (r *listingRepository) List(context.Context) ([]domain.Tenant, error) {
	r.listings++
	return r.tenants, nil
}

type keysetRepository struct{ *listingRepository }

func (r keysetRepository) IDsAfter(_ context.Context, after uint, limit int) ([]uint, error) {
	return r.page(after, limit, false), nil
}

func (r keysetRepository) AllIDsAfter(_ context.Context, after uint, limit int) ([]uint, error) {
	return r.page(after, limit, true), nil
}

func (r keysetRepository) page(after uint, limit int, archived bool) []uint {
	ids := []uint{}
	for _, tenant := range r.tenants {
		if tenant.ID > after && (archived || tenant.Status != domain.StatusArchived) && len(ids) < limit {
			ids = append(ids, tenant.ID)
		}
	}
	return ids
}

// PERF-015, ADR-23 R61.5: Tenants.After pages non-archived tenants after the
// cursor and Stores.After every tenant, archived included, by keyset when the
// repository offers it, without loading the full list.
func TestTenantsAfter(t *testing.T) {
	base := &listingRepository{}
	for id := uint(1); id <= 6; id++ {
		status := domain.StatusActive
		if id == 3 {
			status = domain.StatusArchived
		}
		base.tenants = append(base.tenants, domain.Tenant{ID: id, Status: status})
	}
	for _, repo := range []contracts.Repository{base, keysetRepository{base}} {
		base.listings = 0
		ops := NewTenants(nil, repo, nil, func() string { return ModeMulti }, func() uint { return 0 })
		first, err := ops.After(context.Background(), 0, 3)
		if err != nil || fmt.Sprint(first) != "[1 2 4]" {
			t.Fatalf("%T first page %v %v", repo, first, err)
		}
		rest, err := ops.After(context.Background(), 4, 3)
		if err != nil || fmt.Sprint(rest) != "[5 6]" {
			t.Fatalf("%T second page %v %v", repo, rest, err)
		}
		stores := NewStores(repo, namedStores{})
		all, err := stores.After(context.Background(), 0, 4)
		if err != nil || fmt.Sprint(all) != "[1 2 3 4]" {
			t.Fatalf("%T Stores.After first page %v %v", repo, all, err)
		}
		if rest, err := stores.After(context.Background(), 4, 4); err != nil || fmt.Sprint(rest) != "[5 6]" {
			t.Fatalf("%T Stores.After second page %v %v", repo, rest, err)
		}
		if _, err := stores.After(context.Background(), 0, 1001); errs.KindOf(err) != errs.Invalid {
			t.Fatalf("Stores.After(limit 1001) = %v; want Invalid", err)
		}
		if _, keyset := repo.(keysetRepository); keyset && base.listings != 0 {
			t.Fatal("keyset paging loaded the full tenant list")
		}
	}
}
