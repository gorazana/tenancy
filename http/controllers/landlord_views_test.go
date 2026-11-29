package controllers

import (
	"encoding/json"
	corecontracts "github.com/gorazana/core/contracts"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/workspace/usecases"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"strings"
	"testing"
)

// The runtime feature test verifies the actual response's platform shell,
// CSRF and form-flash behavior. These tests exercise the props builders;
// React tests cover input/control rendering.
var everything = landlordAbilities{Create: true, Update: true, Archive: true, AddDomain: true, RemoveDomain: true, Migrate: true, Transfer: true, ViewTiers: true, CreateTier: true, UpdateTier: true, DeleteTier: true}

func sameQuery(path string) string { return path }

func landlordRecord() recordInput {
	return recordInput{
		Details: contracts.TenantDetails{Tenant: domain.Tenant{ID: 1, Name: "A <script> tenant", Slug: "alpha", Status: "active", LicenseStatus: "active", Connection: "tenant_shared"}},
		Profile: domain.Profile{Contact: "<script> contact", LogoPath: "private/logo.png"},
		Can:     props.TenantAbilities{Update: true, Archive: true, AddDomain: true, RemoveDomain: true, ProvisionOwner: true, Migrate: true, Transfer: true},
		Shared:  "tenant_shared", Path: "/admin/tenants/1", Tab: "overview", OwnerReady: true,
		Database: props.TenantDatabase{CanRunTransfer: true, CanIsolate: true},
	}
}

func TestLandlordViewsUseThePlatformWorkspaceAndEscapeTenantData(t *testing.T) {
	shell := corehttp.BuildShellView(&corehttp.WorkspaceShell{Realm: corehttp.RealmPlatform, Actor: &corecontracts.WorkspaceActor{ID: 1, Name: "Operator"}, Current: &usecases.Current{App: corecontracts.WorkspaceApp{Key: "tenancy", Name: "Tenants", Icon: "tenants"}, Sections: []usecases.Section{{WorkspaceSection: corecontracts.WorkspaceSection{Key: "tenants", Label: "Tenants", Glyph: "tenant", Href: "/admin/tenants"}, Current: true}}}})
	if shell.Realm != corehttp.RealmPlatform || shell.Current.Name != "Tenants" || shell.Current.Sections[0].Key != "tenants" {
		t.Fatal("lost platform workspace")
	}
	tenant := domain.Tenant{ID: 1, Name: "A <script> tenant", Slug: "alpha", Status: "active", Connection: "tenant_shared"}
	directory := props.TenantsPage{Rows: []props.TenantRow{tenantRowProps(tenant, "", "tenant_shared", tenantMenu(english(), tenant, everything, sameQuery))}}
	archive := directory.Rows[0].Menu[len(directory.Rows[0].Menu)-1]
	if archive.Label != "Archive" || archive.Fields["confirm"] != "1" {
		t.Fatal("archive confirmation field missing")
	}
	drawer := directory
	drawer.Drawer = &props.TenantDrawer{Creating: true, Action: tenantsPath, CloseURL: tenantsPath, Form: props.TenantForm{Name: "Alpha", Slug: "alpha", LicenseStatus: "active"}}
	record := recordPage(landlordRecord())
	tiers := tierPage(english(), []domain.Tier{{Code: "standard", Name: "<script> tier", Description: "<script> description", Active: true}}, "", nil, nil, everything)
	if len(tiers.Rows) != 1 || len(tiers.Rows[0].Menu) != 3 || tiers.Rows[0].Menu[2].Fields["confirm"] != "1" {
		t.Fatalf("tier row menu = %+v", tiers.Rows)
	}
	for name, page := range map[string]any{"directory": directory, "drawer": drawer, "record": record, "tiers": tiers} {
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{"<script>", "private/logo.png", "tenant_shared", "tdb_", "layouts/workspace", "csrf"} {
				if strings.Contains(string(encoded), forbidden) {
					t.Fatalf("unexpected browser data %q: %s", forbidden, encoded)
				}
			}
		})
	}
}
func TestLandlordDetailKeepsRecoveryAndHidesOrdinaryWritesDuringTransfer(t *testing.T) {
	in := landlordRecord()
	in.Tab = "database"
	in.Database.TransferTarget = "isolated"
	in.Details.Tenant = domain.Tenant{ID: 1, Name: "Alpha", Status: "moving", Connection: "tenant_shared", PendingConnection: "isolated"}
	page := recordPage(in)
	if page.Editable || !page.Busy {
		t.Fatal("ordinary-write gate lost during transfer")
	}
	if page.Database == nil || page.Database.TransferTarget != "isolated" || !page.Database.Pending || !page.Database.CanRunTransfer {
		t.Fatal("recorded transfer cannot be resumed")
	}
	// A moving tenant's row offers only View.
	if menu := tenantMenu(english(), in.Details.Tenant, everything, sameQuery); len(menu) != 1 || menu[0].Label != "View" {
		t.Fatalf("moving tenant menu = %+v", menu)
	}
	// Tenant.test.tsx verifies all ordinary forms are absent under this gate.
}
func TestLandlordOwnerPasswordsNeverRenderExistingValues(t *testing.T) {
	in := landlordRecord()
	in.OwnerName = "Initial owner"
	in.OwnerEmail = "owner@example.test"
	page := recordPage(in)
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if page.OwnerName != "Initial owner" || page.OwnerEmail != "owner@example.test" {
		t.Fatal("safe owner values lost")
	}
	// The props have no password field at all, so none can be rendered.
	if strings.Contains(string(encoded), "password") {
		t.Fatal("owner passwords in page props")
	}
	// The routed feature scenario proves request passwords are never flashed;
	// React tests prove both password inputs start blank and clear on finish.
}
