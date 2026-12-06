package fixture

import (
	"context"
	"net/http"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/contracts/route"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	tenancymodule "github.com/gorazana/tenancy"
)

// SyntheticIdentity is the explicit test control surface of Core's optional
// fakeauth fixture. Production authentication ports remain provider-neutral;
// no test credentials or login endpoint are added to the application.
type SyntheticIdentity interface {
	PutLandlord(corecontracts.LandlordAccount)
	DeleteLandlord(uint)
	Grant(context.Context, uint, ...string) error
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
	identity.PutLandlord(corecontracts.LandlordAccount{ID: 41, Name: "Synthetic operator", Email: email, Status: "active"})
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
