package providers

import (
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
)

func apiOperations() []module.APIOperation {
	errors := []module.APIError{{Status: 401, Description: "Authentication required"}, {Status: 403, Description: "Permission denied"}, {Status: 404, Description: "Tenant or realm not found"}, {Status: 409, Description: "Tenant state conflict"}, {Status: 422, Description: "Invalid request"}, {Status: 500, Description: "Internal server error"}, {Status: 503, Description: "Tenant storage temporarily unavailable"}}
	return []module.APIOperation{
		module.APIOperation{Method: "GET", Path: "/api/admin/tenants", OperationID: "tenancy.tenants.index", Summary: "List tenants with their domains", Response: props.APITenants{}, Ability: "tenancy.tenants.view", Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants", OperationID: "tenancy.tenants.create", Summary: "Create a tenant", Request: requests.Create{}, Response: props.APICreatedTenant{}, Status: 201, Ability: "tenancy.tenants.create", Errors: errors},
		module.APIOperation{Method: "GET", Path: "/api/admin/tenants/{id}", OperationID: "tenancy.tenants.show", Summary: "Read a tenant with its domains", Response: props.APITenantRecord{}, Ability: "tenancy.tenants.view", Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants/{id}/domains", OperationID: "tenancy.domains.create", Summary: "Assign an exact domain to a tenant", Request: requests.Domain{}, Status: 204, Ability: "tenancy.domains.create", Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants/{id}/members", OperationID: "tenancy.members.create", Summary: "Associate a platform operator with a tenant", Request: requests.Member{}, Status: 204, Ability: "tenancy.members.create", Errors: errors},
		module.APIOperation{Method: "PATCH", Path: "/api/admin/tenants/{id}/status", OperationID: "tenancy.tenants.status", Summary: "Change tenant status", Request: requests.Status{}, Status: 204, Ability: "tenancy.tenants.update", Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants/{id}/transfer", OperationID: "tenancy.databases.transfer", Summary: "Transfer tenant storage", Request: requests.Transfer{}, Status: 204, Ability: "tenancy.databases.transfer", Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants/{id}/migrate", OperationID: "tenancy.databases.migrate", Summary: "Apply tenant storage migrations", Status: 204, Ability: "tenancy.databases.migrate", Errors: errors},
		module.APIOperation{Method: "GET", Path: "/api/admin/tenants/assigned", OperationID: "tenancy.memberships.index", Summary: "List tenants assigned to the current operator", Response: props.APIMemberships{}, Errors: errors},
		module.APIOperation{Method: "POST", Path: "/api/admin/tenants/selection", OperationID: "tenancy.selection.store", Summary: "Select an assigned tenant", Request: requests.Select{}, Response: props.APISelection{}, Errors: errors},
		module.APIOperation{Method: "GET", Path: "/api/workspace", OperationID: "tenancy.workspace.show", Summary: "Read the current tenant workspace", Response: props.APISelection{}, Errors: errors},
	}
}
