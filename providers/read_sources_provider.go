package providers

import (
	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/readsources"
	"github.com/gorazana/tenancy/usecases"
)

// TenancyReadSourcesProvider installs only a current-scope read source.
type TenancyReadSourcesProvider struct{}

var _ module.Integration = (*TenancyReadSourcesProvider)(nil)

func (*TenancyReadSourcesProvider) Integrates() []string {
	return []string{corecontracts.ReadSourceRegistryBinding}
}

func (*TenancyReadSourcesProvider) Relationship() binding.Relationship {
	return binding.Relationship{Dependencies: []string{corecontracts.ReadSourceRegistryBinding, AdministrationBinding, security.PermissionsBinding}}
}
func (*TenancyReadSourcesProvider) Register(foundation.Application) {}
func (*TenancyReadSourcesProvider) Boot(app foundation.Application) {
	mustBootIntegration(corecontracts.ReadSourceRegistryBinding, func() error {
		registry, err := makeService[corecontracts.ReadSourceRegistry](app, corecontracts.ReadSourceRegistryBinding)
		if err != nil {
			return err
		}
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return err
		}
		checker, err := makeService[security.Permissions](app, security.PermissionsBinding)
		if err != nil {
			return err
		}
		return registry.RegisterSource(&readsources.CurrentProfile{Admin: admin, Permissions: checker})
	})
}

// TenancyDocumentVocabularyProvider is separate from neutral source discovery.
type TenancyDocumentVocabularyProvider struct{}

var _ module.Integration = (*TenancyDocumentVocabularyProvider)(nil)

func (*TenancyDocumentVocabularyProvider) Integrates() []string {
	return []string{corecontracts.DocumentRegistryBinding}
}

func (*TenancyDocumentVocabularyProvider) Relationship() binding.Relationship {
	return binding.Relationship{Dependencies: []string{corecontracts.DocumentRegistryBinding}}
}
func (*TenancyDocumentVocabularyProvider) Register(foundation.Application) {}
func (*TenancyDocumentVocabularyProvider) Boot(app foundation.Application) {
	mustBootIntegration(corecontracts.DocumentRegistryBinding, func() error {
		registry, err := makeService[corecontracts.DocumentRegistry](app, corecontracts.DocumentRegistryBinding)
		if err != nil {
			return err
		}
		return registry.RegisterTemplatePack(readsources.DocumentPack())
	})
}

// mustBootIntegration runs only from a provider selected by Registry.Providers.
// Missing or broken selected services refuse boot without exposing private text.
func mustBootIntegration(key string, boot func() error) {
	defer func() {
		if failure := recover(); failure != nil {
			cause, _ := failure.(error)
			const code = "tenancy.integration.unavailable"
			typed := errs.New(errs.Unavailable, code, code)
			if cause != nil {
				typed = errs.Wrap(cause, errs.Unavailable, code)
				typed.Message = code
			}
			typed.Params = map[string]string{"binding": key}
			panic(typed)
		}
	}()
	if err := boot(); err != nil {
		panic(err)
	}
}
