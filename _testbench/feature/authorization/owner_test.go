package authorization_test

import (
	"fmt"
	"net/http"
	"testing"

	"app/bootstrap"
	"github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
)

func TestTenantCreatorCannotAssignAnotherOwner(t *testing.T) {
	app := featuretest.BrowserFixture(t, bootstrap.Setup)
	operator := featuretest.New(t, app.MakeRoute(), "localhost")
	operator.Login(featuretest.BrowserLandlordEmail, featuretest.BrowserPassword)
	accounts, err := facades.Resolve[contracts.LandlordAccounts](contracts.LandlordAccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	operatorID, err := accounts.LandlordUserID(t.Context(), featuretest.BrowserLandlordEmail)
	if err != nil {
		t.Fatal(err)
	}
	var permission uint
	if err := app.MakeOrm().Query().Raw("SELECT id FROM permissions WHERE name = ?", "tenancy.tenants.create").Scan(&permission); err != nil || permission == 0 {
		t.Fatalf("tenant creation permission: %d %v", permission, err)
	}
	const email = "creator@example.test"
	operator.JSON(http.MethodPost, "/admin/users", map[string]any{
		"name": "Tenant creator", "email": email, "password": featuretest.BrowserPassword,
		"permissions": []string{fmt.Sprint(permission)},
	}, http.StatusCreated)
	creator := featuretest.New(t, app.MakeRoute(), "localhost")
	creator.Login(email, featuretest.BrowserPassword)
	// SEC-012: naming another owner would grant that person membership.
	creator.JSON(http.MethodPost, "/api/admin/tenants", map[string]any{
		"name": "Other owner", "slug": "other-owner", "owner_id": operatorID,
	}, http.StatusForbidden)
	creator.JSON(http.MethodPost, "/api/admin/tenants", map[string]any{
		"name": "Own tenant", "slug": "own-tenant",
	}, http.StatusCreated)
}
