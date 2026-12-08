package tenancymodule

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/binding"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/module/manifest"
)

func TestPublishedManifestDeclaresOptionalSecurityCapabilities(t *testing.T) {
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
	// ADR-23 R59.8.1: accounts and catalogue are optional; identity and
	// permissions are not required at all (open mode is a valid composition).
	for _, capability := range []string{security.AccountsBinding, security.CatalogueBinding} {
		if requirement, ok := required[capability]; !ok || !requirement.Optional || requirement.Range != "^1" {
			t.Errorf("optional security capability %s is not declared at ^1: %+v", capability, requirement)
		}
	}
	for _, capability := range []string{security.IdentityBinding, security.PermissionsBinding} {
		if _, ok := required[capability]; ok {
			t.Errorf("manifest still requires %s", capability)
		}
	}
	wantTables := []string{"tenants", "tenant_domains", "tenant_landlord_access", "tenant_database_claims", "tenant_tiers", "tenant_profiles", "tenant_databases", "tenant_tier_servers", "tenant_restore_claims"}
	if !slices.Equal(metadata.Storage.Installation, wantTables) || len(metadata.Storage.Scoped) != 0 {
		t.Fatalf("manifest changed tenancy's installation table ownership: %+v", metadata.Storage)
	}
}

// Core's provider plan refuses a provider that depends on a capability its
// own module provides unless the manifest also requires it
// (core.capability.undeclared, reason not_in_requires).
func TestProvidersDependOnlyOnRequiredOwnCapabilities(t *testing.T) {
	metadata := Module().Manifest()
	provided := make(map[string]bool, len(metadata.Provides))
	for _, provision := range metadata.Provides {
		provided[provision.Capability] = true
	}
	required := make(map[string]bool, len(metadata.Requires))
	for _, requirement := range metadata.Requires {
		required[requirement.Capability] = true
	}
	for _, provider := range Module().Providers() {
		related, ok := provider.(interface{ Relationship() binding.Relationship })
		if !ok {
			continue
		}
		relationship := related.Relationship()
		for _, dependency := range relationship.Dependencies {
			if provided[dependency] && !slices.Contains(relationship.Bindings, dependency) && !required[dependency] {
				t.Errorf("%T depends on %s, which module.json provides but does not require", provider, dependency)
			}
		}
	}
}
