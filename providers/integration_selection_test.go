package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/module/manifest"
	"github.com/gorazana/core/testing/fakes"
	"github.com/gorazana/tenancy/readsources"
	"github.com/gorazana/tenancy/usecases"
)

func TestIntegrationProvidersDeclareOptionalManifestRequirements(t *testing.T) {
	raw, err := os.ReadFile("../module.json")
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := manifest.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range optionalProviders() {
		t.Run(tc.name, func(t *testing.T) {
			integration, ok := tc.provider.(module.Integration)
			if !ok || !slices.Equal(integration.Integrates(), []string{tc.binding}) {
				t.Fatal("provider does not declare its exact optional capability")
			}
			relation := tc.provider.(foundation.ServiceProviderWithRelations).Relationship()
			if !slices.Contains(relation.Dependencies, tc.binding) {
				t.Fatal("optional registry ordering dependency was removed")
			}
			for _, dependency := range relation.Dependencies {
				found := false
				for _, requirement := range metadata.Requires {
					if requirement.Capability == dependency {
						found = true
						if requirement.Range != "^1" || requirement.Optional != (dependency == tc.binding) {
							t.Fatalf("provider requirement changed: %+v", requirement)
						}
					}
				}
				if !found {
					t.Fatalf("missing provider requirement %s", dependency)
				}
			}
		})
	}
}

func TestOptionalProvidersFinalizeWithoutIntegrationBindings(t *testing.T) {
	for _, tc := range optionalProviders() {
		t.Run(tc.name, func(t *testing.T) {
			for _, present := range []bool{false, true} {
				t.Run(fmt.Sprintf("registry_present=%v", present), func(t *testing.T) {
					app := fakes.App(t)
					cfg := frameworkconfig.NewApplication(filepath.Join(t.TempDir(), "missing.env"))
					cfg.Add("core.capabilities", map[string]any{})
					app.Instance(binding.Config, cfg)
					admin := &usecases.Administration{}
					checker := &struct {
						security.Permissions
					}{}
					reads, documents := &integrationReadRegistry{}, &integrationDocumentRegistry{}
					ports := &integrationPorts{values: map[string]any{}}
					var requirements []manifest.Requirement
					for _, dependency := range tc.provider.(foundation.ServiceProviderWithRelations).Relationship().Dependencies {
						requirements = append(requirements, manifest.Requirement{Capability: dependency, Range: "^1", Optional: dependency == tc.binding})
						switch dependency {
						case AdministrationBinding:
							ports.values[dependency] = admin
						case security.PermissionsBinding:
							ports.values[dependency] = checker
						}
					}
					if present {
						if tc.binding == corecontracts.ReadSourceRegistryBinding {
							ports.values[tc.binding] = reads
						} else {
							ports.values[tc.binding] = documents
						}
					}
					var capabilities []manifest.Capability
					for _, name := range ports.Relationship().Bindings {
						capabilities = append(capabilities, manifest.Capability{Capability: name, Version: manifest.APIVersion{Major: 1}})
					}
					core := module.New([]byte(fmt.Sprintf(`{"schema":2,"key":"core","package":%q,"version":%q,"core":%q,"title":"Core","summary":"Integration fixture"}`, manifest.CorePackage, module.CoreVersion, "^"+module.CoreVersion)))
					registry := module.NewRegistry(core, integrationModule(t, "tenancy", nil, requirements, tc.provider), integrationModule(t, "ports", capabilities, nil, ports))
					module.Bind(app, registry)
					selected := registry.Providers(cfg)
					if err := registry.Err(); err != nil {
						t.Fatal(err)
					}
					if slices.Contains(selected, tc.provider) != present {
						t.Fatal("integration selection did not match capability availability")
					}
					for _, provider := range selected {
						provider.Register(app)
					}
					for _, provider := range selected {
						provider.Boot(app)
					}
					if err := registry.Finalize(); err != nil {
						t.Fatalf("optional integration finalization failed: %v", err)
					}
					if _, installed := registry.Module("tenancy"); !installed {
						t.Fatal("omission removed the installed module")
					}
					if !present {
						if len(reads.sources)+len(documents.packs) != 0 {
							t.Fatal("omitted provider registered contributions")
						}
						return
					}
					if tc.binding == corecontracts.ReadSourceRegistryBinding {
						if len(reads.sources) != 1 {
							t.Fatal("selected source provider did not register exactly once")
						}
						profile, ok := reads.sources[0].(*readsources.CurrentProfile)
						if !ok || profile.Admin != admin || profile.Permissions != checker || profile.Schema().SourceID != readsources.SourceID {
							t.Fatal("source payload or owning application changed")
						}
					} else if len(documents.packs) != 1 || !reflect.DeepEqual(documents.packs[0], readsources.DocumentPack()) {
						t.Fatal("document vocabulary registration changed")
					}
				})
			}
		})
	}
}

func TestSelectedIntegrationRegistrationFailuresAreSafe(t *testing.T) {
	for _, tc := range optionalProviders() {
		for _, panics := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/panic=%v", tc.name, panics), func(t *testing.T) {
				app := fakes.App(t)
				private := errors.New("synthetic private integration credential")
				reads := &integrationReadRegistry{failure: private, panics: panics}
				documents := &integrationDocumentRegistry{failure: private, panics: panics}
				app.Instance(corecontracts.ReadSourceRegistryBinding, reads)
				app.Instance(corecontracts.DocumentRegistryBinding, documents)
				app.Instance(AdministrationBinding, &usecases.Administration{})
				app.Instance(security.PermissionsBinding, &struct {
					security.Permissions
				}{})
				err := optionalBootError(t, func() { tc.provider.Boot(app) })
				assertIntegrationBootError(t, err, tc.binding)
				if !errors.Is(err, private) {
					t.Fatal("registration failure lost its cause")
				}
				if len(reads.sources)+len(documents.packs) != 1 {
					t.Fatal("registration was skipped or retried")
				}
			})
		}
	}
}

type integrationPorts struct{ values map[string]any }

func (p *integrationPorts) Relationship() binding.Relationship {
	keys := make([]string, 0, len(p.values))
	for key := range p.values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return binding.Relationship{Bindings: keys}
}
func (p *integrationPorts) Register(app foundation.Application) {
	for key, value := range p.values {
		app.Instance(key, value)
	}
}
func (*integrationPorts) Boot(foundation.Application) {}

func integrationModule(t *testing.T, key string, provided []manifest.Capability, required []manifest.Requirement, providers ...foundation.ServiceProvider) module.Module {
	t.Helper()
	raw, err := json.Marshal(manifest.Manifest{Schema: 2, Key: key, Package: "example.test/" + key, Version: "1.0.0", Core: "^0.9.0", Title: key, Summary: "Integration fixture", Provides: provided, Requires: required})
	if err != nil {
		t.Fatal(err)
	}
	return module.New(raw, providers...)
}

type integrationReadRegistry struct {
	corecontracts.ReadSourceRegistry
	sources []corecontracts.ReadSource
	failure error
	panics  bool
}

func (r *integrationReadRegistry) RegisterSource(source corecontracts.ReadSource) error {
	r.sources = append(r.sources, source)
	if r.panics {
		panic(r.failure)
	}
	return r.failure
}

type integrationDocumentRegistry struct {
	corecontracts.DocumentRegistry
	packs   []corecontracts.DocumentTemplatePack
	failure error
	panics  bool
}

func (r *integrationDocumentRegistry) RegisterTemplatePack(pack corecontracts.DocumentTemplatePack) error {
	r.packs = append(r.packs, pack)
	if r.panics {
		panic(r.failure)
	}
	return r.failure
}
