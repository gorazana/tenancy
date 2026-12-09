package fixture

import (
	"context"
	"net/http"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/contracts/route"
	"github.com/gorazana/core/contracts/security"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancymodule "github.com/gorazana/tenancy"
)

// SyntheticIdentity is the explicit test control surface of Core's optional
// fakeauth fixture. Production authentication ports remain provider-neutral;
// no test credentials or login endpoint are added to the application.
//
// An invited account holds nothing until it is accepted (ADR-23 R59.7.1);
// Deactivate is the fixture's only way to take an account's effect away
// (it has no deletion since core v0.9.0).
type SyntheticIdentity interface {
	PutLandlord(security.Account)
	Grant(context.Context, uint, ...string) error
	Accept(context.Context, kernelscope.ActorID) error
	Deactivate(context.Context, kernelscope.ActorID) error
	WithTenantIdentity(context.Context, uint, uint) context.Context
}

func Synthetic(t *testing.T) (SyntheticIdentity, bool) {
	t.Helper()
	if !featuretest.ModuleInstalled(facades.App(), "fakeauth") {
		return nil, false
	}
	identity, err := facades.Resolve[SyntheticIdentity]("fakeauth.fixture")
	if err != nil {
		t.Fatal(err)
	}
	return identity, true
}

// LandlordRoute injects an authenticated context only when the independently
// installed synthetic provider is selected. Real providers use their login flow.
func LandlordRoute(t *testing.T, app foundation.Application, email string) (route.Route, bool) {
	t.Helper()
	identity, synthetic := Synthetic(t)
	if !synthetic {
		return app.MakeRoute(), false
	}
	identity.PutLandlord(security.Account{ID: 41, Name: "Synthetic operator", Email: email, Active: true})
	var permissions []string
	for _, permission := range tenancymodule.Permissions() {
		permissions = append(permissions, permission.Name)
	}
	if err := identity.Grant(context.Background(), 41, permissions...); err != nil {
		t.Fatal(err)
	}
	return RouteFor(app.MakeRoute(), identity, 0, 41), true
}

func RouteFor(router route.Route, identity SyntheticIdentity, tenantID, userID uint) route.Route {
	return identityRoute{Route: router, identity: identity, tenantID: tenantID, userID: userID}
}

type identityRoute struct {
	route.Route
	identity SyntheticIdentity
	tenantID uint
	userID   uint
}

func (r identityRoute) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	ctx := r.identity.WithTenantIdentity(request.Context(), r.tenantID, r.userID)
	r.Route.ServeHTTP(w, request.WithContext(ctx))
}

// Enter puts tenant in scope through the bound tenancy.tenants port, as
// production code does (ADR-23 R45, R61.1). The caller releases it.
func Enter(t *testing.T, tenant kernelscope.TenantID) (context.Context, func()) {
	t.Helper()
	tenants, err := facades.Resolve[coretenancy.Tenants](coretenancy.TenantsBinding)
	if err != nil {
		t.Fatal(err)
	}
	ctx, release, err := tenants.Enter(context.Background(), tenant)
	if err != nil {
		t.Fatalf("enter tenant %d: %v", tenant, err)
	}
	return ctx, release
}
