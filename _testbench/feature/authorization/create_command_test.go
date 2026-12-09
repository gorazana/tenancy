package authorization_test

import (
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/facades"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

// ADR-23 R62.3: tenant:create saves the tenant with its web address and
// invites the owner named by --owner-name and --owner-email in one
// creation; a rerun with an existing owner changes nothing.
func TestTenantCreateCommandInvitesTheOwner(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	app := fixture.Browser(t)
	artisan := app.MakeArtisan()
	repository, err := facades.Resolve[contracts.Repository](contracts.RepositoryBinding)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	// The owner is named by both flags or neither; nothing is created.
	if err := artisan.Call("tenant:create --name=Half --slug=half --domain=half.example.test --owner-email=half@example.test"); err == nil {
		t.Fatal("--owner-email without --owner-name was accepted")
	}
	if tenant, err := repository.FindByHost(t.Context(), "half.example.test"); err == nil || tenant != nil {
		t.Fatalf("a refused command saved a tenant: %+v %v", tenant, err)
	}
	const flags = "tenant:create --name=Northwind --slug=northwind --domain=northwind.example.test --owner-name=Northwind-owner --owner-email=owner@northwind.example.test"
	if err := artisan.Call(flags); err != nil {
		t.Fatal(err)
	}
	tenant, err := repository.FindByHost(t.Context(), "northwind.example.test")
	if err != nil || tenant == nil {
		t.Fatalf("tenant:create saved no tenant on its web address: %v", err)
	}
	owner := func() (security.Account, bool) {
		t.Helper()
		ctx, release := fixture.Enter(t, kernelscope.TenantID(tenant.ID))
		defer release()
		account, found, err := accounts.ByEmail(ctx, "owner@northwind.example.test")
		if err != nil {
			t.Fatal(err)
		}
		return account, found
	}
	invited, found := owner()
	if !found || invited.Active || !invited.Owner || invited.Name != "Northwind-owner" {
		t.Fatalf("tenant:create did not invite the owner: %+v %v", invited, found)
	}
	// A rerun repairs the catalogue and finds the owner: nothing changes.
	if err := artisan.Call(flags); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if again, found := owner(); !found || again.ID != invited.ID {
		t.Fatalf("a rerun changed the owner: %+v %v", again, found)
	}
	tenants, err := repository.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, listed := range tenants {
		if listed.Slug == "northwind" || listed.Slug == "northwind-2" {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("a rerun created another tenant: %+v", tenants)
	}
}
