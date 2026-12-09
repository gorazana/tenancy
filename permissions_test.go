package tenancymodule

import (
	"slices"
	"testing"

	"github.com/gorazana/core/contracts/security"
)

func TestPermissionCatalogueKeepsInstallationGrants(t *testing.T) {
	var declarations []security.Permission = Permissions()
	want := []string{
		"tenancy.tenants.delete", "tenancy.domains.delete", "tenancy.tiers.view",
		"tenancy.tiers.create", "tenancy.tiers.update", "tenancy.tiers.delete",
		"tenancy.tenants.view", "tenancy.tenants.create", "tenancy.tenants.update",
		"tenancy.domains.create", "tenancy.members.create", "tenancy.owners.manage", "tenancy.databases.migrate",
		"tenancy.databases.transfer",
	}
	var names []string
	for _, declaration := range declarations {
		names = append(names, declaration.Name)
		if declaration.Available != security.InstallationOnly || declaration.Label == "" {
			t.Errorf("installation grant lost its scope or label: %#v", declaration)
		}
	}
	if !slices.Equal(names, want) {
		t.Fatalf("tenancy installation catalogue = %v; want %v", names, want)
	}
}
