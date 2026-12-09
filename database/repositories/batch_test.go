package repositories

import (
	"context"
	"reflect"
	"testing"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// PERF-F7: TenantsByID returns what Get returns for each known tenant (tier
// state included), in ID order, without unknown IDs.
func TestTenantsByIDEqualsGetForEachTenant(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	if err := repo.SaveTier(ctx, contracts.TierInput{Code: "gold", Name: "Gold", Active: true}); err != nil {
		t.Fatal(err)
	}
	ids := []uint{}
	for i, name := range []string{"Alpha", "Beta", "Gamma"} {
		input := contracts.TenantInput{Name: name, Slug: "tenant-" + string(rune('a'+i)), OperatorID: 41, LicenseStatus: domain.LicenseActive}
		if i == 1 {
			input.TierCode = "gold"
		}
		tenant, err := repo.CreateTenant(ctx, input, "shared")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tenant.ID)
	}
	if err := repo.ArchiveTenant(ctx, ids[2], true); err != nil {
		t.Fatal(err)
	}
	got, err := repo.TenantsByID(ctx, ids[2], 999999, ids[0], ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d tenants", len(got))
	}
	for i, id := range ids {
		want, err := repo.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got[i], *want) {
			t.Errorf("tenant %d: batch %+v, Get %+v", id, got[i], *want)
		}
	}
	if !got[1].TierActive || got[2].Status != domain.StatusArchived {
		t.Fatalf("tier state or archive lost: %+v", got)
	}
	if none, err := repo.TenantsByID(ctx); err != nil || len(none) != 0 {
		t.Fatalf("no IDs: %v %v", none, err)
	}
}
