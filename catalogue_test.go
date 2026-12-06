package tenancymodule

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/module/manifest"
)

func TestPublishedManifestRequiresIdentityCapabilitiesWithoutProviderModule(t *testing.T) {
	raw, err := os.ReadFile("module.json")
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := manifest.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Version != "0.6.0" || metadata.Core != "^0.9.0" || !metadata.Protected {
		t.Fatalf("manifest does not declare the protected coordinated release: %+v", metadata)
	}
	required := make(map[string]manifest.Requirement, len(metadata.Requires))
	for _, requirement := range metadata.Requires {
		required[requirement.Capability] = requirement
		if strings.HasPrefix(requirement.Capability, "access.") {
			t.Errorf("provider-owned binding leaked into manifest: %s", requirement.Capability)
		}
	}
	for _, capability := range []string{security.IdentityBinding, security.PermissionsBinding, security.AccountsBinding} {
		requirement, ok := required[capability]
		if !ok || requirement.Optional || requirement.Range != "^1" {
			t.Errorf("manifest does not require identity capability %s at version 1: %+v", capability, requirement)
		}
	}
	if catalogue, ok := required[security.CatalogueBinding]; !ok || !catalogue.Optional || catalogue.Range != "^1" {
		t.Error("optional security catalogue is not declared")
	}
	wantTables := []string{"tenants", "tenant_domains", "tenant_landlord_access", "tenant_database_claims", "tenant_tiers", "tenant_profiles", "tenant_databases", "tenant_tier_servers", "tenant_restore_claims"}
	if !slices.Equal(metadata.Storage.Installation, wantTables) || len(metadata.Storage.Scoped) != 0 {
		t.Fatalf("manifest changed tenancy's installation table ownership: %+v", metadata.Storage)
	}
}
