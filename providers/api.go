package providers

import (
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
)

// apiOperation keeps documentation private until the API package owns it.
// Only rule is contributed to the application's authorization catalogue.
type apiOperation struct {
	rule                 pipeline.RouteRule
	operationID, summary string
	request, response    any
	status               int
	errors               []apiError
}

type apiError struct {
	status      int
	description string
}

func apiOperations() []apiOperation {
	errors := []apiError{{status: 401, description: "Authentication required"}, {status: 403, description: "Permission denied"}, {status: 404, description: "Tenant or realm not found"}, {status: 409, description: "Tenant state conflict"}, {status: 422, description: "Invalid request"}, {status: 500, description: "Internal server error"}, {status: 503, description: "Tenant storage temporarily unavailable"}}
	return []apiOperation{
		{rule: pipeline.RouteRule{Method: "GET", Path: "/api/admin/tenants", Permission: "tenancy.tenants.view"}, operationID: "tenancy.tenants.index", summary: "List tenants with their domains", response: props.APITenants{}, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants", Permission: "tenancy.tenants.create"}, operationID: "tenancy.tenants.create", summary: "Create a tenant", request: requests.Create{}, response: props.APICreatedTenant{}, status: 201, errors: errors},
		{rule: pipeline.RouteRule{Method: "GET", Path: "/api/admin/tenants/{id}", Permission: "tenancy.tenants.view"}, operationID: "tenancy.tenants.show", summary: "Read a tenant with its domains", response: props.APITenantRecord{}, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants/{id}/domains", Permission: "tenancy.domains.create"}, operationID: "tenancy.domains.create", summary: "Assign an exact domain to a tenant", request: requests.Domain{}, status: 204, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants/{id}/members", Permission: "tenancy.members.create"}, operationID: "tenancy.members.create", summary: "Associate a platform operator with a tenant", request: requests.Member{}, status: 204, errors: errors},
		{rule: pipeline.RouteRule{Method: "PATCH", Path: "/api/admin/tenants/{id}/status", Permission: "tenancy.tenants.update"}, operationID: "tenancy.tenants.status", summary: "Change tenant status", request: requests.Status{}, status: 204, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants/{id}/transfer", Permission: "tenancy.databases.transfer"}, operationID: "tenancy.databases.transfer", summary: "Transfer tenant storage", request: requests.Transfer{}, status: 204, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants/{id}/migrate", Permission: "tenancy.databases.migrate"}, operationID: "tenancy.databases.migrate", summary: "Apply tenant storage migrations", status: 204, errors: errors},
		{rule: pipeline.RouteRule{Method: "GET", Path: "/api/admin/tenants/assigned"}, operationID: "tenancy.memberships.index", summary: "List tenants assigned to the current operator", response: props.APIMemberships{}, errors: errors},
		{rule: pipeline.RouteRule{Method: "POST", Path: "/api/admin/tenants/selection"}, operationID: "tenancy.selection.store", summary: "Select an assigned tenant", request: requests.Select{}, response: props.APISelection{}, errors: errors},
		{rule: pipeline.RouteRule{Method: "GET", Path: "/api/workspace"}, operationID: "tenancy.workspace.show", summary: "Read the current tenant workspace", response: props.APISelection{}, errors: errors},
	}
}
