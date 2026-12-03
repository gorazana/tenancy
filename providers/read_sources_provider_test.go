package providers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	framework "github.com/goravel/framework/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/testing/fakes"
)

func optionalProviders() []struct {
	name     string
	binding  string
	provider foundation.ServiceProvider
	typedNil any
} {
	return []struct {
		name     string
		binding  string
		provider foundation.ServiceProvider
		typedNil any
	}{
		{"read sources", corecontracts.ReadSourceRegistryBinding, &TenancyReadSourcesProvider{}, (*struct {
			corecontracts.ReadSourceRegistry
		})(nil)},
		{"documents", corecontracts.DocumentRegistryBinding, &TenancyDocumentVocabularyProvider{}, (*struct{ corecontracts.DocumentRegistry })(nil)},
	}
}

func optionalBootError(t *testing.T, boot func()) (err error) {
	t.Helper()
	defer func() {
		if value := recover(); value != nil {
			var ok bool
			err, ok = value.(error)
			if !ok {
				t.Fatalf("provider boot panicked with a non-error: %T", value)
			}
		}
	}()
	boot()
	return nil
}

func TestOptionalProvidersBootWithoutRegistries(t *testing.T) {
	for _, provider := range optionalProviders() {
		t.Run(provider.name, func(t *testing.T) {
			// No administration/checker services are registered either: absence
			// of the integration must short-circuit before resolving them.
			app := fakes.App(t)
			if err := optionalBootError(t, func() { provider.provider.Boot(app) }); err != nil {
				t.Fatalf("absent optional integration prevented boot: %v", err)
			}
		})
	}
}

func TestOptionalProvidersKeepBrokenRegistriesFatal(t *testing.T) {
	for _, provider := range optionalProviders() {
		failed := errors.New("optional registry initialization failed")
		nested := framework.NewBindingNotFoundError("integration.storage")
		for _, tc := range []struct {
			name  string
			value any
			err   error
		}{
			{"initialization", nil, failed},
			{"nested absence", nil, fmt.Errorf("initialize registry: %w", nested)},
			{"wrong type", "invalid registry", nil},
			{"nil", nil, nil},
			{"typed nil", provider.typedNil, nil},
		} {
			t.Run(provider.name+"/"+tc.name, func(t *testing.T) {
				app := fakes.App(t)
				app.Bind(provider.binding, func(foundation.Application) (any, error) { return tc.value, tc.err })
				err := optionalBootError(t, func() { provider.provider.Boot(app) })
				if tc.err != nil {
					if !errors.Is(err, tc.err) {
						t.Fatalf("broken optional registry was ignored or its cause lost: %v", err)
					}
					return
				}
				var mismatch *BindingTypeError
				if !errors.As(err, &mismatch) || mismatch.Binding != provider.binding {
					t.Fatalf("invalid optional registry was accepted: %v", err)
				}
			})
		}
	}
}

func TestOptionalProvidersFinalizeWithoutIntegrationBindings(t *testing.T) {
	for _, provider := range optionalProviders() {
		t.Run(provider.name, func(t *testing.T) {
			app := fakes.App(t)
			app.Instance(AdministrationBinding, struct{}{})
			app.Instance(corecontracts.PermissionCheckerBinding, struct{}{})
			metadata := []byte(`{"schema":2,"key":"fixture","package":"example.test/fixture","version":"1.0.0","core":"^0.8.0","title":"Fixture","summary":"Optional integration fixture"}`)
			registry := module.NewRegistry(module.New(metadata, provider.provider))
			module.Bind(app, registry)
			if err := registry.Finalize(); err != nil {
				t.Fatalf("optional integration became a required runtime binding: %v", err)
			}
		})
	}
}
