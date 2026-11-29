package tenancymodule

import "github.com/gorazana/core/contracts"

// Permissions declares the tenancy module catalogue.
func Permissions() []contracts.PermissionDefinition {
	return []contracts.PermissionDefinition{
		{Name: "tenancy.tenants.delete", Module: "tenancy", Description: "Archive and restore tenant tenants"},
		{Name: "tenancy.domains.delete", Module: "tenancy", Description: "Remove tenant domains"},
		{Name: "tenancy.tiers.view", Module: "tenancy", Description: "View tenancy tiers"},
		{Name: "tenancy.tiers.create", Module: "tenancy", Description: "Create tenancy tiers"},
		{Name: "tenancy.tiers.update", Module: "tenancy", Description: "Update tenancy tiers"},
		{Name: "tenancy.tiers.delete", Module: "tenancy", Description: "Delete unused tenancy tiers"},
		{Name: "tenancy.tenants.view", Module: "tenancy", Description: "View and manage the tenant directory"},
		{Name: "tenancy.tenants.create", Module: "tenancy", Description: "Create tenant tenants"},
		{Name: "tenancy.tenants.update", Module: "tenancy", Description: "Suspend or reactivate tenant tenants"},
		{Name: "tenancy.domains.create", Module: "tenancy", Description: "Assign tenant domains"},
		{Name: "tenancy.members.create", Module: "tenancy", Description: "Assign users to tenants"},
		{Name: "tenancy.databases.migrate", Module: "tenancy", Description: "Apply registered tenant database migrations"},
		{Name: "tenancy.databases.transfer", Module: "tenancy", Description: "Transfer tenants between configured database connections"},
	}
}
