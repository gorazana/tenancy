package repositories

import (
	"context"
	"errors"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"testing"
	"time"
)

func TestTierAndPlacementSaveAtomically(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	server := "eu"
	if err := repo.SaveTier(ctx, contracts.TierInput{Code: "premium", Name: "Premium", Active: true, Server: &server}); err != nil {
		t.Fatal(err)
	}
	servers, err := repo.TierServers(ctx)
	if err != nil || servers["premium"] != server {
		t.Fatalf("placement = %v, %v", servers, err)
	}
	if _, err := repo.pool.Exec(`CREATE TRIGGER refuse_placement BEFORE INSERT ON tenant_tier_servers WHEN NEW.server = 'broken' BEGIN SELECT RAISE(ABORT, 'placement unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	server = "broken"
	for _, code := range []string{"new", "premium"} {
		if err := repo.SaveTier(ctx, contracts.TierInput{Code: code, Name: "Changed", Server: &server}); err == nil {
			t.Fatal("placement failure accepted")
		}
	}
	tiers, err := repo.Tiers(ctx)
	if err != nil || len(tiers) != 1 || tiers[0].Name != "Premium" || !tiers[0].Active {
		t.Fatalf("partial tier write = %+v, %v", tiers, err)
	}
	servers, err = repo.TierServers(ctx)
	if err != nil || servers["premium"] != "eu" {
		t.Fatalf("placement changed after failure = %v, %v", servers, err)
	}
}

func TestAdministrationMetadataPagingArchiveAndTier(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	if err := repo.SaveTier(ctx, contracts.TierInput{Code: "tenant", Name: "Tenant", Active: true}); err != nil {
		t.Fatal(err)
	}
	end := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	tenant, err := repo.CreateTenant(ctx, contracts.TenantInput{Name: "Tenant 100%", Slug: "tenant-one", OperatorID: 41, TierCode: "tenant", LicenseStatus: domain.LicenseTrial, LicenseEndsAt: &end}, "shared")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Create(ctx, "Other Tenant", "other", "shared", 42); err != nil {
		t.Fatal(err)
	}
	page, err := repo.SearchTenants(ctx, contracts.TenantQuery{Search: "100%", Page: 1, PerPage: 1})
	if err != nil || page.Total != 1 || len(page.Tenants) != 1 || !page.Tenants[0].TierActive {
		t.Fatalf("page %+v err %v", page, err)
	}
	if err = repo.AddDomain(ctx, tenant.ID, "one.example.com"); err != nil {
		t.Fatal(err)
	}
	details, err := repo.TenantDetails(ctx, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Tier == nil || !details.Tenant.TierActive || len(details.Operators) != 1 || len(details.Domains) != 1 || details.Tenant.LicenseEndsAt == nil || !details.Tenant.LicenseEndsAt.Equal(end) {
		t.Fatalf("details %+v", details)
	}
	if err = repo.DeleteTier(ctx, "tenant"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("assigned tier deletion %v", err)
	}
	if err = repo.ArchiveTenant(ctx, tenant.ID, true); err != nil {
		t.Fatal(err)
	}
	archived, err := repo.Get(ctx, tenant.ID)
	if err != nil || archived.Status != domain.StatusArchived || archived.ArchivedAt == nil {
		t.Fatalf("archive %+v %v", archived, err)
	}
	if err = repo.ArchiveTenant(ctx, tenant.ID, false); err != nil {
		t.Fatal(err)
	}
	restored, err := repo.Get(ctx, tenant.ID)
	if err != nil || restored.Status != domain.StatusSuspended || restored.ArchivedAt != nil {
		t.Fatalf("restore %+v %v", restored, err)
	}
	if err = repo.RemoveDomain(ctx, tenant.ID, "one.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.FindByHost(ctx, "one.example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removed domain %v", err)
	}
}

func TestPrimaryDomainFirstSwitchAndGuardedRemoval(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Primary", "primary", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.Create(ctx, "Other", "other", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	// The first domain of each tenant becomes its primary; later ones do not.
	for _, add := range []struct {
		id   uint
		host string
	}{{tenant.ID, "zeta.example.test"}, {tenant.ID, "alpha.example.test"}, {other.ID, "other.example.test"}, {tenant.ID, "zeta.example.test"}} {
		if err = repo.AddDomain(ctx, add.id, add.host); err != nil {
			t.Fatal(add.host, err)
		}
	}
	primaries := func(id uint) map[string]bool {
		t.Helper()
		domains, err := repo.Domains(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		flags := map[string]bool{}
		for _, d := range domains[id] {
			flags[d.Host] = d.Primary
		}
		return flags
	}
	if got := primaries(tenant.ID); len(got) != 2 || !got["zeta.example.test"] || got["alpha.example.test"] {
		t.Fatalf("first domain was not primary: %v", got)
	}
	if got := primaries(other.ID); !got["other.example.test"] {
		t.Fatalf("other tenant's first domain: %v", got)
	}
	// The primary cannot be deleted while another domain remains, even if a
	// caller skipped the use-case check.
	if err = repo.RemoveDomain(ctx, tenant.ID, "zeta.example.test"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("primary removal: %v", err)
	}
	if err = repo.SetPrimaryDomain(ctx, tenant.ID, "ALPHA.example.test"); err != nil {
		t.Fatal(err)
	}
	if got := primaries(tenant.ID); !got["alpha.example.test"] || got["zeta.example.test"] {
		t.Fatalf("switch: %v", got)
	}
	if err = repo.SetPrimaryDomain(ctx, tenant.ID, "alpha.example.test"); err != nil {
		t.Fatalf("re-selecting the primary: %v", err)
	}
	// Another tenant's host or an unknown host is never made primary, and a
	// refused switch rolls back the cleared flag.
	if err = repo.SetPrimaryDomain(ctx, tenant.ID, "other.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign host: %v", err)
	}
	if got := primaries(tenant.ID); !got["alpha.example.test"] {
		t.Fatalf("a refused switch cleared the primary: %v", got)
	}
	if got := primaries(other.ID); !got["other.example.test"] {
		t.Fatalf("a refused switch changed another tenant: %v", got)
	}
	// The one-primary index refuses a second primary written directly.
	if _, err = repo.query(ctx).Exec("UPDATE tenant_domains SET is_primary = ? WHERE host = ?", true, "zeta.example.test"); err == nil {
		t.Fatal("a second primary domain was stored")
	}
	if err = repo.RemoveDomain(ctx, tenant.ID, "zeta.example.test"); err != nil {
		t.Fatal(err)
	}
	// The last domain may go even though it is primary; the next one added
	// becomes primary again.
	if err = repo.RemoveDomain(ctx, tenant.ID, "alpha.example.test"); err != nil {
		t.Fatal(err)
	}
	if err = repo.AddDomain(ctx, tenant.ID, "next.example.test"); err != nil {
		t.Fatal(err)
	}
	details, err := repo.TenantDetails(ctx, tenant.ID)
	if err != nil || len(details.Domains) != 1 || !details.Domains[0].Primary {
		t.Fatalf("details %+v %v", details.Domains, err)
	}
}

// ADR-23 R62.3: the tenant and its primary domain are saved in one
// transaction; a host already bound rolls the tenant back.
func TestCreateTenantSavesItsHostInTheSameTransaction(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.CreateTenant(ctx, contracts.TenantInput{Name: "Hosted", Slug: "hosted", Host: "Hosted.Example.Test", OperatorID: 41}, "shared")
	if err != nil {
		t.Fatal(err)
	}
	domains, err := repo.Domains(ctx, tenant.ID)
	if err != nil || len(domains[tenant.ID]) != 1 || domains[tenant.ID][0].Host != "hosted.example.test" || !domains[tenant.ID][0].Primary {
		t.Fatalf("domains = %+v, %v", domains, err)
	}
	if _, err := repo.CreateTenant(ctx, contracts.TenantInput{Name: "Copy", Slug: "copy", Host: "hosted.example.test", OperatorID: 41}, "shared"); !errors.Is(err, domain.ErrHostTaken) {
		t.Fatalf("taken host = %v; want ErrHostTaken", err)
	}
	if rows, err := repo.pool.Count("SELECT COUNT(*) FROM tenants WHERE slug = 'copy'"); err != nil || rows != 0 {
		t.Fatalf("a refused host kept %d tenant rows: %v", rows, err)
	}
	if _, err := repo.CreateTenant(ctx, contracts.TenantInput{Name: "Bad", Slug: "bad", Host: "not a host", OperatorID: 41}, "shared"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid host = %v", err)
	}
}
