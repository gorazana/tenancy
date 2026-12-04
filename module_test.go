package tenancymodule

import (
	"context"
	"testing"

	frameworkfoundation "github.com/goravel/framework/foundation"
	"github.com/gorazana/core/module"
)

func TestModuleConstructionAndStoreInspectionArePassive(t *testing.T) {
	previous := frameworkfoundation.App
	frameworkfoundation.App = nil
	t.Cleanup(func() { frameworkfoundation.App = previous })
	descriptor := Module()
	metadata := descriptor.Manifest()
	if metadata.Key != "tenancy" || metadata.Version != "0.5.0" || !metadata.Protected {
		t.Fatalf("static manifest = %#v", metadata)
	}
	providers := descriptor.Providers()
	if len(providers) != 4 {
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
