package controllers

import (
	"encoding/json"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/contracts"
	tenancy "github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTenantPageOmitsStorageInternalsAndBuildsPagination(t *testing.T) {
	end := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	tenant := tenancy.Tenant{ID: 7, Name: "<Tenant>", Slug: "tenant", Status: "active", Connection: "tdb_secret", PendingConnection: "pending_secret", CleanupConnection: "cleanup_secret", LicenseEndsAt: &end}
	idle := tenant
	idle.PendingConnection, idle.CleanupConnection = "", ""
	page := props.TenantsPage{
		Rows:       []props.TenantRow{tenantRowProps(tenant, "", "sqlite", tenantMenu(english(), idle, everything, sameQuery))},
		Pagination: corehttp.Pagination("/admin/tenants", url.Values{"status": {"active"}}, 1, 10, 11, 10, 25),
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"tdb_", "pending_secret", "cleanup_secret", "Connection", "<Tenant>"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("unexpected value %q in props", secret)
		}
	}
	menu := page.Rows[0].Menu
	if len(page.Rows) != 1 || !page.Rows[0].Isolated || page.Rows[0].LicenseEndsAt != "2027-01-02" || page.Rows[0].LicenseStatus != "active" || menu[len(menu)-1].Fields["confirm"] != "1" {
		t.Fatalf("row lost presentation: %+v", page.Rows)
	}
	// N14: page navigation retains the selected page size and active filter.
	if len(page.Pagination.Sizes) != 2 || !page.Pagination.Sizes[0].Selected || page.Pagination.Sizes[1].Selected {
		t.Fatalf("wrong page sizes: %+v", page.Pagination.Sizes)
	}
	if page.Pagination.NextURL != "/admin/tenants?page=2&per_page=10&status=active" || page.Pagination.PreviousURL != "" || page.Pagination.Pages[1].URL == "" {
		t.Fatalf("wrong pagination: %+v", page.Pagination)
	}
	if corehttp.Pagination("/admin/tenants", nil, 1, 25, 1).NextURL != "" {
		t.Fatal("last page must not fetch itself")
	}
}

func TestTenantRecordLimitsDatabaseMetadataToAuthorizedActiveTab(t *testing.T) {
	in := recordInput{
		Details:  contracts.TenantDetails{Tenant: tenancy.Tenant{ID: 1, Name: "<Tenant>", Connection: "tdb_private", PendingConnection: "tdb_pending", CleanupConnection: "tdb_cleanup"}},
		Profile:  tenancy.Profile{LogoPath: "private/logo.png"},
		Can:      props.TenantAbilities{Transfer: true},
		Database: props.TenantDatabase{ID: "random-db-id", TransferTarget: "tdb_pending"},
	}
	for _, tab := range []string{"overview", "profile", "domains", "people", "lifecycle"} {
		in.Tab = tab
		page := recordPage(in)
		encoded, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if page.Database != nil || strings.Contains(string(encoded), "tdb_") || strings.Contains(string(encoded), "random-db-id") || strings.Contains(string(encoded), "private/logo.png") {
			t.Fatalf("private database fields on %s: %s", tab, encoded)
		}
	}
	in.Tab = "database"
	page := recordPage(in)
	if page.Database == nil || page.Database.ID != "random-db-id" || page.Database.TransferTarget != "tdb_pending" || !page.Database.Pending || !page.Database.Cleanup {
		t.Fatal("authorized database tab lost recovery")
	}
	in.Can.Transfer = false
	if recordPage(in).Database != nil {
		t.Fatal("unauthorized database props")
	}
}
