package tenancymodule

import (
	"context"
	"slices"
	"testing"

	"github.com/goravel/framework/contracts/binding"
	frameworkfoundation "github.com/goravel/framework/foundation"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/module"
)

func TestModuleConstructionAndStoreInspectionArePassive(t *testing.T) {
	previous := frameworkfoundation.App
	frameworkfoundation.App = nil
	t.Cleanup(func() { frameworkfoundation.App = previous })
	descriptor := Module()
	metadata := descriptor.Manifest()
	if metadata.Key != "tenancy" || metadata.Version != "0.6.0" || !metadata.Protected {
		t.Fatalf("static manifest = %#v", metadata)
	}
	providers := descriptor.Providers()
	if len(providers) != 6 {
		t.Fatalf("provider count = %d", len(providers))
	}
	if _, ok := providers[0].(module.Configurer); !ok {
		t.Fatal("configuration is not attached to the provider")
	}
	inspection, ok := descriptor.(module.StoreInspection)
	if !ok {
		t.Fatal("store inspection is not discoverable on the module value")
	}
	inspector, err := inspection.StoreInspector()
	if err != nil || inspector == nil {
		t.Fatalf("passive inspector = %v, %v", inspector, err)
	}
	if observations, err := inspector.InspectTables(context.Background(), module.TableRequest{}); err != nil || len(observations) != 0 {
		t.Fatalf("empty inspection consulted runtime state: %v, %v", observations, err)
	}
}

// ADR-21, ADR-23 R49: tenancy.stores and tenancy.tenants are each bound by
// one provider that binds nothing else.
func TestStoreOwnerPortsHaveOneProviderEach(t *testing.T) {
	for _, capability := range []string{coretenancy.StoresBinding, coretenancy.TenantsBinding} {
		var owners [][]string
		for _, provider := range Module().Providers() {
			related, ok := provider.(interface{ Relationship() binding.Relationship })
			if !ok {
				continue
			}
			if bindings := related.Relationship().Bindings; slices.Contains(bindings, capability) {
				owners = append(owners, bindings)
			}
		}
		if len(owners) != 1 || len(owners[0]) != 1 {
			t.Errorf("%s is bound by %v; want one provider binding only it", capability, owners)
		}
	}
}
