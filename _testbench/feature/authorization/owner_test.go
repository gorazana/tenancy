package authorization_test

import (
	"net/http"
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
)

func TestTenantCreatorCannotAssignAnotherOwner(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	app := fixture.Browser(t)
	_, synthetic := fixture.LandlordRoute(t, app, fixture.OperatorEmail)
	if !synthetic {
		// The operator Defender's browser seed created (ADR-23 R59.6 §3).
		fixture.SignIn(t, app, "localhost", fixture.OperatorEmail, fixture.OperatorPassword)
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	// Operators are installation accounts (tenant 0).
	installation := kernelscope.WithTenant(t.Context(), 0)
	operator, found, err := accounts.ByEmail(installation, fixture.OperatorEmail)
	if err != nil || !found || operator.ID == 0 {
		t.Fatalf("installation operator %s: %+v %v %v", fixture.OperatorEmail, operator, found, err)
	}
	const email = "creator@example.test"
	var creator *featuretest.Client
	if synthetic {
		identity, _ := fixture.Synthetic(t)
		identity.PutLandlord(security.Account{ID: 43, Name: "Tenant creator", Email: email, Active: true})
		if err := identity.Grant(t.Context(), 43, "tenancy.tenants.create"); err != nil {
			t.Fatal(err)
		}
		creator = featuretest.New(t, fixture.RouteFor(app.MakeRoute(), identity, 0, 43), "localhost")
		creator.JSON(http.MethodGet, "/api/admin/tenants", nil, http.StatusForbidden)
	} else {
		// The creator is invited holding only tenant creation through the
		// security.Accounts port (ADR-23 R43, R59.2) and accepts through
		// Defender's own accept route; Defender's browser Configure
		// captures the invitation mail.
		if _, err := accounts.Invite(installation, security.Invitation{Name: "Tenant creator", Email: email, Grant: []string{"tenancy.tenants.create"}}); err != nil {
			t.Fatal(err)
		}
		creator = fixture.Accept(t, app, "localhost", email, "Creator-fixture-only-731!")
	}
	// SEC-012: naming another owner would grant that person membership.
	creator.JSON(http.MethodPost, "/api/admin/tenants", map[string]any{
		"name": "Other owner", "slug": "other-owner", "owner_id": uint(operator.ID),
	}, http.StatusForbidden)
	creator.JSON(http.MethodPost, "/api/admin/tenants", map[string]any{
		"name": "Own tenant", "slug": "own-tenant",
	}, http.StatusCreated)
}
