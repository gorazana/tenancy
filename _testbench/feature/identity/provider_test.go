package identity_test

import (
	"context"
	"fmt"
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// This scenario runs in the alternative-provider app and complements the
// shared browser/primary-domain/transfer scenarios. There is no account schema,
// login route, concrete authentication package, or fabricated compatibility table.
func TestAlternativeProviderTenantMembershipAndRealmIsolation(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	app := fixture.Browser(t)
	identity, synthetic := fixture.Synthetic(t)
	if !synthetic {
		t.Skip("requires the independently installed synthetic identity provider")
	}
	if featuretest.ModuleInstalled(app, "access") {
		t.Fatal("alternative-provider test must run with zero Defender modules")
	}
	for _, table := range []string{"users", "roles", "permissions", "member_users", "member_roles", "member_permissions"} {
		if app.MakeSchema().HasTable(table) {
			t.Fatalf("alternative provider unexpectedly created authentication table %q", table)
		}
	}
	router, _ := fixture.LandlordRoute(t, app, featuretest.BrowserLandlordEmail)
	landlord := featuretest.New(t, router, "localhost")
	landlord.JSON("GET", "/api/admin/tenants", nil, 200)
	create := func(name, slug, host string) uint {
		t.Helper()
		response := landlord.JSON("POST", "/api/admin/tenants", map[string]any{"name": name, "slug": slug}, 201)
		id := featuretest.ID(response["tenant"])
		if id == 0 {
			t.Fatalf("tenant was not created: %v", response)
		}
		landlord.JSON("POST", fmt.Sprintf("/api/admin/tenants/%d/domains", id), map[string]any{"host": host}, 204)
		return id
	}
	first := create("First organisation", "first", "first.example.test")
	second := create("Second organisation", "second", "second.example.test")
	landlord.JSON("POST", fmt.Sprintf("/api/admin/tenants/%d/members", first), map[string]any{"user_id": 42}, 204)
	repository, err := facades.Resolve[contracts.Repository](contracts.RepositoryBinding)
	if err != nil {
		t.Fatal(err)
	}
	if member, err := repository.IsMember(t.Context(), first, 42); err != nil || !member {
		t.Fatalf("provider account membership missing: %v, %v", member, err)
	}
	if tenants, err := repository.ListForUser(t.Context(), 42); err != nil || len(tenants) != 1 || tenants[0].ID != first {
		t.Fatalf("provider account received incorrect tenants: %v, %v", tenants, err)
	}
	identity.PutLandlord(corecontracts.LandlordAccount{ID: 42, Name: "Inactive operator", Status: "inactive"})
	if member, err := repository.IsMember(t.Context(), first, 42); err != nil || member {
		t.Fatalf("inactive account retained membership effect: %v, %v", member, err)
	}
	identity.DeleteLandlord(42)
	if tenants, err := repository.ListForUser(t.Context(), 42); err != nil || len(tenants) != 0 {
		t.Fatalf("deleted account retained membership list: %v, %v", tenants, err)
	}
	admin, ok := repository.(contracts.AdministrationRepository)
	if !ok {
		t.Fatal("administration repository missing")
	}
	details, err := admin.TenantDetails(t.Context(), first)
	if err != nil || len(details.Operators) != 1 || details.Operators[0].UserID != 41 {
		t.Fatalf("deleted operator appeared in administration: %+v, %v", details.Operators, err)
	}
	accounts, err := facades.Resolve[corecontracts.TenantAccounts](corecontracts.TenantAccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{first, second} {
		tenant, err := repository.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		ctx := contracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(id)), tenant.Connection)
		if _, _, err := accounts.ProvisionOwner(ctx, corecontracts.TenantOwnerInput{Name: "Synthetic owner", Email: fmt.Sprintf("owner-%d@example.test", id), Password: "test-only-password"}); err != nil {
			t.Fatal(err)
		}
	}
	// A platform claim does not authenticate on a tenant domain, and a valid
	// tenant claim does not authenticate another tenant with the same owner ID.
	landlord.Host = "first.example.test"
	landlord.Send("GET", "/api/workspace", nil, "", "application/json", 401)
	firstOwner := featuretest.New(t, fixture.RouteFor(app.MakeRoute(), identity, first, 1), "first.example.test")
	firstOwner.JSON("GET", "/api/workspace", nil, 200)
	firstOwner.Host = "second.example.test"
	firstOwner.Send("GET", "/api/workspace", nil, "", "application/json", 401)
	firstOwner.Host = "unknown.example.test"
	firstOwner.Send("GET", "/api/workspace", nil, "", "application/json", 404)
	firstOwner.Host = "first.example.test"
	if err := repository.SetStatus(t.Context(), first, domain.StatusSuspended); err != nil {
		t.Fatal(err)
	}
	firstOwner.Send("GET", "/api/workspace", nil, "", "application/json", 403)
}
