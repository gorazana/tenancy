package identity_test

import (
	"fmt"
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	"github.com/gorazana/core/contracts/security"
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
	router, _ := fixture.LandlordRoute(t, app, fixture.OperatorEmail)
	landlord := featuretest.New(t, router, "localhost")
	landlord.JSON("GET", "/api/admin/tenants", nil, 200)
	// One call creates the tenant with its web address and invites its
	// owner (ADR-23 R62.3); the link is returned to the person who asked.
	create := func(name, slug, host string) uint {
		t.Helper()
		response := landlord.JSON("POST", "/api/admin/tenants", map[string]any{"name": name, "slug": slug, "host": host,
			"owner_name": "Synthetic owner", "owner_email": "owner-" + slug + "@example.test"}, 201)
		id := featuretest.ID(response["tenant"])
		if id == 0 {
			t.Fatalf("tenant was not created: %v", response)
		}
		invitation, _ := response["owner_invitation"].(map[string]any)
		if status := invitation["status"]; (status != "mailed" && status != "link") || invitation["link"] == "" || invitation["link"] == nil {
			t.Fatalf("owner invitation of %s: %v", slug, response)
		}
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
	identity.PutLandlord(security.Account{ID: 42, Name: "Inactive operator", Active: false})
	if member, err := repository.IsMember(t.Context(), first, 42); err != nil || member {
		t.Fatalf("inactive account retained membership effect: %v, %v", member, err)
	}
	// The synthetic provider has no deletion since core v0.9.0: its
	// deactivation through the provider is the account losing its effect.
	if err := identity.Deactivate(kernelscope.WithTenant(t.Context(), 0), 42); err != nil {
		t.Fatal(err)
	}
	if tenants, err := repository.ListForUser(t.Context(), 42); err != nil || len(tenants) != 0 {
		t.Fatalf("deactivated account retained membership list: %v, %v", tenants, err)
	}
	admin, ok := repository.(contracts.AdministrationRepository)
	if !ok {
		t.Fatal("administration repository missing")
	}
	details, err := admin.TenantDetails(t.Context(), first)
	// Administration lists suspended operators and omits deleted accounts
	// (deletion, which the synthetic provider cannot simulate since core
	// v0.9.0, is covered by TestTenantDetailsBatchesProviderAccountsAndPreservesOrder).
	if err != nil || len(details.Operators) != 2 || details.Operators[0].UserID != 41 || details.Operators[1].UserID != 42 {
		t.Fatalf("administration operators: %+v, %v", details.Operators, err)
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	for id, slug := range map[uint]string{first: "first", second: "second"} {
		ctx, release := fixture.Enter(t, kernelscope.TenantID(id))
		owner, found, err := accounts.ByEmail(ctx, "owner-"+slug+"@example.test")
		if err == nil && (!found || owner.Active || !owner.Owner) {
			t.Fatalf("invited owner of %s: %+v (found %v)", slug, owner, found)
		}
		if err == nil {
			// An invited account holds nothing until accepted (ADR-23 R59.7.1).
			err = identity.Accept(ctx, owner.ID)
		}
		release()
		if err != nil {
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
