package usecases

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// summaryRepository serves the same tenants through the one-at-a-time
// TenantDetails and, when batch is set, the TenantBatch reads.
type summaryRepository struct {
	contracts.AdministrationRepository
	tenants        map[uint]domain.Tenant
	domains        map[uint][]domain.Domain
	details, batch int
	domainCalls    int
}

func (r *summaryRepository) TenantDetails(_ context.Context, id uint) (contracts.TenantDetails, error) {
	r.details++
	t, ok := r.tenants[id]
	if !ok {
		return contracts.TenantDetails{}, domain.ErrNotFound
	}
	return contracts.TenantDetails{Tenant: t, Domains: append([]domain.Domain{}, r.domains[id]...), Operators: []domain.Operator{{UserID: 1}}, Tier: &domain.Tier{Code: t.TierCode}}, nil
}

type batchRepository struct{ *summaryRepository }

func (r batchRepository) TenantsByID(_ context.Context, ids ...uint) ([]domain.Tenant, error) {
	r.batch++
	out := []domain.Tenant{}
	for _, id := range ids {
		if t, ok := r.tenants[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r batchRepository) Domains(_ context.Context, ids ...uint) (map[uint][]domain.Domain, error) {
	r.domainCalls++
	out := map[uint][]domain.Domain{}
	for _, id := range ids {
		if d := r.domains[id]; len(d) > 0 {
			out[id] = d
		}
	}
	return out, nil
}

func summaryFixture() *summaryRepository {
	start := domain.Tenant{ID: 1, Name: "North", Slug: "north", Status: domain.StatusActive, TierCode: "gold", LicenseStatus: domain.LicenseActive}
	return &summaryRepository{tenants: map[uint]domain.Tenant{
		1: start,
		2: {ID: 2, Name: "South", Slug: "south", Status: domain.StatusSuspended, LicenseStatus: domain.LicenseTrial},
		3: {ID: 3, Name: "Old", Slug: "old", Status: domain.StatusArchived},
	}, domains: map[uint][]domain.Domain{1: {{Host: "a.north.test"}, {Host: "b.north.test"}}}}
}

func TestSummariesReadAllTenantsInOneBatch(t *testing.T) {
	ids := []uint{3, 1, 2, 1, 0, 404}
	slow := summaryFixture()
	want, err := (&Administration{repo: slow}).Summaries(context.Background(), ids, true)
	if err != nil {
		t.Fatal(err)
	}
	if slow.details != 4 { // 3, 1, 2, 404 once each
		t.Fatalf("fallback read %d tenants", slow.details)
	}
	fast := summaryFixture()
	got, err := (&Administration{repo: batchRepository{fast}}).Summaries(context.Background(), ids, true)
	if err != nil {
		t.Fatal(err)
	}
	if fast.batch != 1 || fast.domainCalls != 1 || fast.details != 0 {
		t.Fatalf("batch %d domains %d details %d, want 1, 1, 0", fast.batch, fast.domainCalls, fast.details)
	}
	if !reflect.DeepEqual(got, want) || len(got) != 3 {
		t.Fatalf("batch %+v\nper tenant %+v", got, want)
	}
	if hosts := got[1].Domains; len(hosts) != 2 || hosts[0].Host != "a.north.test" || got[1].Tier != nil || len(got[1].Operators) != 0 {
		t.Fatalf("summary %+v", got[1])
	}
	fast = summaryFixture()
	if _, err := (&Administration{repo: batchRepository{fast}}).Summaries(context.Background(), ids, false); err != nil || fast.domainCalls != 0 {
		t.Fatalf("domains read without being asked: %v %d", err, fast.domainCalls)
	}
	if none, err := (&Administration{repo: batchRepository{fast}}).Summaries(context.Background(), []uint{0}, true); err != nil || len(none) != 0 || fast.batch != 1 {
		t.Fatalf("no IDs: %v %v %d", none, err, fast.batch)
	}
}

func TestLicencesAndDirectoryNamesComeFromOneBatch(t *testing.T) {
	repo := summaryFixture()
	admin := &Administration{repo: batchRepository{repo}}
	licences, err := Licensing{Admin: admin}.Licences(context.Background(), []uint{1, 2, 404})
	if err != nil || repo.batch != 1 || repo.domainCalls != 0 {
		t.Fatalf("%v batch %d domains %d", err, repo.batch, repo.domainCalls)
	}
	want := corecontracts.TenantLicence{TenantID: 1, Name: "North", Slug: "north", Status: domain.StatusActive, TierCode: "gold", Licence: domain.LicenseActive}
	if len(licences) != 2 || !reflect.DeepEqual(licences[1], want) || licences[2].Licence != domain.LicenseTrial {
		t.Fatalf("licences %+v", licences)
	}
	one, err := Licensing{Admin: admin}.Licence(context.Background(), 1)
	if err != nil || !reflect.DeepEqual(one, want) {
		t.Fatalf("licence %+v %v", one, err)
	}
	if _, err := (Licensing{Admin: admin}).Licence(context.Background(), 404); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown tenant: %v", err)
	}
}
