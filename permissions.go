package tenancymodule

import "github.com/gorazana/core/contracts/security"

// Permissions declares the tenancy module catalogue.
func Permissions() []security.Permission {
	return []security.Permission{
		{Name: "tenancy.tenants.delete", Installation: true, Label: "Archive and restore tenant tenants"},
		{Name: "tenancy.domains.delete", Installation: true, Label: "Remove tenant domains"},
		{Name: "tenancy.tiers.view", Installation: true, Label: "View tenancy tiers"},
		{Name: "tenancy.tiers.create", Installation: true, Label: "Create tenancy tiers"},
		{Name: "tenancy.tiers.update", Installation: true, Label: "Update tenancy tiers"},
		{Name: "tenancy.tiers.delete", Installation: true, Label: "Delete unused tenancy tiers"},
		{Name: "tenancy.tenants.view", Installation: true, Label: "View and manage the tenant directory"},
		{Name: "tenancy.tenants.create", Installation: true, Label: "Create tenant tenants"},
		{Name: "tenancy.tenants.update", Installation: true, Label: "Suspend or reactivate tenant tenants"},
		{Name: "tenancy.domains.create", Installation: true, Label: "Assign tenant domains"},
		{Name: "tenancy.members.create", Installation: true, Label: "Assign users to tenants"},
		{Name: "tenancy.databases.migrate", Installation: true, Label: "Apply registered tenant database migrations"},
		{Name: "tenancy.databases.transfer", Installation: true, Label: "Transfer tenants between configured database connections"},
	}
}
