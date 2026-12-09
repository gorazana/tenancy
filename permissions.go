package tenancymodule

import "github.com/gorazana/core/contracts/security"

// Permissions declares the tenancy module catalogue.
func Permissions() []security.Permission {
	return []security.Permission{
		{Name: "tenancy.tenants.delete", Available: security.InstallationOnly, Label: "Archive and restore tenant tenants"},
		{Name: "tenancy.domains.delete", Available: security.InstallationOnly, Label: "Remove tenant domains"},
		{Name: "tenancy.tiers.view", Available: security.InstallationOnly, Label: "View tenancy tiers"},
		{Name: "tenancy.tiers.create", Available: security.InstallationOnly, Label: "Create tenancy tiers"},
		{Name: "tenancy.tiers.update", Available: security.InstallationOnly, Label: "Update tenancy tiers"},
		{Name: "tenancy.tiers.delete", Available: security.InstallationOnly, Label: "Delete unused tenancy tiers"},
		{Name: "tenancy.tenants.view", Available: security.InstallationOnly, Label: "View and manage the tenant directory"},
		{Name: "tenancy.tenants.create", Available: security.InstallationOnly, Label: "Create tenant tenants"},
		{Name: "tenancy.tenants.update", Available: security.InstallationOnly, Label: "Suspend or reactivate tenant tenants"},
		{Name: "tenancy.domains.create", Available: security.InstallationOnly, Label: "Assign tenant domains"},
		{Name: "tenancy.members.create", Available: security.InstallationOnly, Label: "Assign users to tenants"},
		{Name: "tenancy.owners.manage", Available: security.InstallationOnly, Label: "Invite tenant owners and send them access links"},
		{Name: "tenancy.databases.migrate", Available: security.InstallationOnly, Label: "Apply registered tenant database migrations"},
		{Name: "tenancy.databases.transfer", Available: security.InstallationOnly, Label: "Transfer tenants between configured database connections"},
	}
}
