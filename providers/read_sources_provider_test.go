package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	framework "github.com/goravel/framework/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/kernel/errs"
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

func TestIntegrationProvidersRequireIncludedRegistry(t *testing.T) {
	for _, provider := range optionalProviders() {
		t.Run(provider.name, func(t *testing.T) {
			// Registry.Providers omits the whole integration when its optional
			// capability has no provider. Once included, a missing actual
			// binding must fail before resolving any downstream dependency.
			app := fakes.App(t)
			err := optionalBootError(t, func() { provider.provider.Boot(app) })
			var missing *framework.BindingNotFoundError
			if !errors.As(err, &missing) || missing.Key != provider.binding {
				t.Fatalf("included provider ignored its missing registry: %v", err)
			}
			assertIntegrationBootError(t, err, provider.binding)
		})
	}
}

func TestOptionalProvidersKeepBrokenRegistriesFatal(t *testing.T) {
	for _, provider := range optionalProviders() {
		failed := errors.New("optional registry initialization failed")
		private := errors.New("synthetic private integration credential")
		nested := framework.NewBindingNotFoundError("integration.storage")
		for _, tc := range []struct {
			name   string
			value  any
			err    error
			panics bool
		}{
			{"initialization", nil, failed, false},
			{"nested absence", nil, fmt.Errorf("initialize registry: %w", nested), false},
			{"wrong type", "invalid registry", nil, false},
			{"nil", nil, nil, false},
			{"typed nil", provider.typedNil, nil, false},
			{"private initialization", nil, private, false},
			{"factory panic", nil, private, true},
			{"factory panic value", "synthetic private integration credential", nil, true},
		} {
			t.Run(provider.name+"/"+tc.name, func(t *testing.T) {
				app := fakes.App(t)
				app.Bind(provider.binding, func(foundation.Application) (any, error) {
					if tc.panics {
						if tc.err != nil {
							panic(tc.err)
						}
						panic(tc.value)
					}
					return tc.value, tc.err
				})
				err := optionalBootError(t, func() { provider.provider.Boot(app) })
				assertIntegrationBootError(t, err, provider.binding)
				if tc.err != nil {
					if !errors.Is(err, tc.err) {
						t.Fatalf("broken optional registry was ignored or its cause lost: %v", err)
					}
					return
				}
				if tc.panics {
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

func assertIntegrationBootError(t *testing.T, err error, binding string) {
	t.Helper()
	var typed *errs.Error
	if !errors.As(err, &typed) || typed.Kind != errs.Unavailable || typed.Code != "tenancy.integration.unavailable" || typed.Params["binding"] != binding {
		t.Fatalf("included integration did not fail with safe typed metadata: %T", err)
	}
	encoded, marshalErr := json.Marshal(typed)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if strings.Contains(err.Error(), "credential") || strings.Contains(string(encoded), "credential") {
		t.Fatal("integration failure exposed private details")
	}
}
