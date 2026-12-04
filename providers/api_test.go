package providers

import (
	"reflect"
	"testing"

	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
)

func TestAPIOperationsCoverJSONRoutes(t *testing.T) {
	want := []struct {
		method, path, permission, operationID string
		request, response                     any
		status                                int
	}{
		{"GET", "/api/admin/tenants", "tenancy.tenants.view", "tenancy.tenants.index", nil, props.APITenants{}, 0},
		{"POST", "/api/admin/tenants", "tenancy.tenants.create", "tenancy.tenants.create", requests.Create{}, props.APICreatedTenant{}, 201},
		{"GET", "/api/admin/tenants/{id}", "tenancy.tenants.view", "tenancy.tenants.show", nil, props.APITenantRecord{}, 0},
		{"POST", "/api/admin/tenants/{id}/domains", "tenancy.domains.create", "tenancy.domains.create", requests.Domain{}, nil, 204},
		{"POST", "/api/admin/tenants/{id}/members", "tenancy.members.create", "tenancy.members.create", requests.Member{}, nil, 204},
		{"PATCH", "/api/admin/tenants/{id}/status", "tenancy.tenants.update", "tenancy.tenants.status", requests.Status{}, nil, 204},
		{"POST", "/api/admin/tenants/{id}/transfer", "tenancy.databases.transfer", "tenancy.databases.transfer", requests.Transfer{}, nil, 204},
		{"POST", "/api/admin/tenants/{id}/migrate", "tenancy.databases.migrate", "tenancy.databases.migrate", nil, nil, 204},
		{"GET", "/api/admin/tenants/assigned", "", "tenancy.memberships.index", nil, props.APIMemberships{}, 0},
		{"POST", "/api/admin/tenants/selection", "", "tenancy.selection.store", requests.Select{}, props.APISelection{}, 0},
		{"GET", "/api/workspace", "", "tenancy.workspace.show", nil, props.APISelection{}, 0},
	}
	operations := apiOperations()
	if len(operations) != len(want) {
		t.Fatalf("operations=%d routes=%d", len(operations), len(want))
	}
	for i, expected := range want {
		operation := operations[i]
		rule := operation.rule
		if rule.Method != expected.method || rule.Path != expected.path || rule.Permission != expected.permission || rule.Public || rule.AnyActor {
			t.Errorf("authorization rule %d = %#v", i, rule)
		}
		if operation.operationID != expected.operationID || operation.summary == "" || operation.status != expected.status || reflect.TypeOf(operation.request) != reflect.TypeOf(expected.request) || reflect.TypeOf(operation.response) != reflect.TypeOf(expected.response) {
			t.Errorf("documentation %d lost its existing identity, schema or status: %#v", i, operation)
		}
		wantErrors := []apiError{{401, "Authentication required"}, {403, "Permission denied"}, {404, "Tenant or realm not found"}, {409, "Tenant state conflict"}, {422, "Invalid request"}, {500, "Internal server error"}, {503, "Tenant storage temporarily unavailable"}}
		if !reflect.DeepEqual(operation.errors, wantErrors) {
			t.Errorf("operation %d error documentation changed: %#v", i, operation.errors)
		}
	}
}
