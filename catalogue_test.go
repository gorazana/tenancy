package tenancymodule

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
)

func TestPublishedManifestRequiresIdentityCapabilitiesWithoutProviderModule(t *testing.T) {
	raw, err := os.ReadFile("module.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version  string `json:"version"`
		Requires struct {
			Modules  []string `json:"modules"`
			Bindings []string `json:"bindings"`
		} `json:"requires"`
		Enhances struct {
			Bindings []string `json:"bindings"`
		} `json:"enhances"`
		RuntimeRequires []string `json:"runtimeRequires"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != catalogueMetadata().Version || manifest.Version != "0.2.0" {
		t.Fatalf("manifest and catalogue versions differ: %s / %s", manifest.Version, catalogueMetadata().Version)
	}
	if len(manifest.Requires.Modules) != 0 {
		t.Fatalf("identity provider was encoded as a module dependency: %v", manifest.Requires.Modules)
	}
	for _, required := range []string{corecontracts.LandlordAccountsBinding, corecontracts.TenantAccountsBinding, corecontracts.CurrentIdentityBinding, corecontracts.PermissionCheckerBinding} {
		if !slices.Contains(manifest.Requires.Bindings, required) {
			t.Errorf("manifest does not require identity capability %s", required)
		}
	}
	for _, binding := range append(append(manifest.Requires.Bindings, manifest.RuntimeRequires...), manifest.Enhances.Bindings...) {
		if strings.HasPrefix(binding, "access.") {
			t.Errorf("provider-owned binding leaked into manifest: %s", binding)
		}
	}
	if !slices.Contains(manifest.Enhances.Bindings, corecontracts.TenantPermissionsBinding) {
		t.Error("optional tenant permission installer is not declared")
	}
}
