package providers

import (
	"errors"

	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"
	framework "github.com/goravel/framework/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/readsources"
	"github.com/gorazana/tenancy/usecases"
)

// TenancyReadSourcesProvider installs only a current-scope read source.
type TenancyReadSourcesProvider struct{}

func (*TenancyReadSourcesProvider) Relationship() binding.Relationship {
	return binding.Relationship{Dependencies: []string{AdministrationBinding, corecontracts.PermissionCheckerBinding}}
}
func (*TenancyReadSourcesProvider) Register(foundation.Application) {}
func (*TenancyReadSourcesProvider) Boot(app foundation.Application) {
	registry, err := makeService[corecontracts.ReadSourceRegistry](app, corecontracts.ReadSourceRegistryBinding)
	if err != nil {
		var missing *framework.BindingNotFoundError
		if errors.As(err, &missing) && missing.Key == corecontracts.ReadSourceRegistryBinding {
			return
		}
		panic(err)
	}
	admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
	if err != nil {
		panic(err)
	}
	checker, err := makeService[corecontracts.PermissionChecker](app, corecontracts.PermissionCheckerBinding)
	if err != nil {
		panic(err)
	}
	if err := registry.RegisterSource(&readsources.CurrentProfile{Admin: admin, Permissions: checker}); err != nil {
		panic(err)
	}
}

// TenancyDocumentVocabularyProvider is separate from neutral source discovery.
type TenancyDocumentVocabularyProvider struct{}

func (*TenancyDocumentVocabularyProvider) Relationship() binding.Relationship {
	return binding.Relationship{}
}
func (*TenancyDocumentVocabularyProvider) Register(foundation.Application) {}
func (*TenancyDocumentVocabularyProvider) Boot(app foundation.Application) {
	registry, err := makeService[corecontracts.DocumentRegistry](app, corecontracts.DocumentRegistryBinding)
	if err != nil {
		var missing *framework.BindingNotFoundError
		if errors.As(err, &missing) && missing.Key == corecontracts.DocumentRegistryBinding {
			return
		}
		panic(err)
	}
	if err := registry.RegisterTemplatePack(readsources.DocumentPack()); err != nil {
		panic(err)
	}
}
