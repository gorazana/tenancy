package workspace

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

type directoryRepository struct {
	contracts.AdministrationRepository
	batches, domainCalls int
}

func (r *directoryRepository) TenantsByID(_ context.Context, ids ...uint) ([]domain.Tenant, error) {
	r.batches++
	out := []domain.Tenant{}
	for _, id := range ids {
		if id <= 3 {
			out = append(out, domain.Tenant{ID: id, Name: map[uint]string{1: "North", 2: "South", 3: "Old"}[id], Status: map[bool]string{true: domain.StatusArchived, false: domain.StatusActive}[id == 3]})
		}
	}
	return out, nil
}
func (r *directoryRepository) Domains(_ context.Context, ids ...uint) (map[uint][]domain.Domain, error) {
	r.domainCalls++
	return map[uint][]domain.Domain{1: {{Host: "a.north.test"}, {Host: "b.north.test"}}}, nil
}

// PERF-F7: Tenants names many tenants in one batch; Tenant is the same
// summary for one ID and keeps reporting an unknown tenant.
func TestDirectoryTenantsAreOneBatch(t *testing.T) {
	repo := &directoryRepository{}
	d := NewDirectory(usecases.NewAdministration(repo, nil, nil))
	got, err := d.Tenants(context.Background(), []uint{1, 2, 3, 9})
	if err != nil || repo.batches != 1 || repo.domainCalls != 1 {
		t.Fatalf("%v batches %d domains %d", err, repo.batches, repo.domainCalls)
	}
	want := map[uint]corecontracts.TenantSummary{
		1: {ID: 1, Name: "North", Status: domain.StatusActive, Domains: []string{"a.north.test", "b.north.test"}},
		2: {ID: 2, Name: "South", Status: domain.StatusActive},
		3: {ID: 3, Name: "Old", Status: domain.StatusArchived},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	one, err := d.Tenant(context.Background(), 1)
	if err != nil || !reflect.DeepEqual(one, want[1]) {
		t.Fatalf("Tenant(1) = %+v %v", one, err)
	}
	if _, err := d.Tenant(context.Background(), 9); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown tenant: %v", err)
	}
}
