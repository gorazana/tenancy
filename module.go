package tenancymodule

import (
	"embed"
	"io/fs"

	"github.com/goravel/framework/contracts/route"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/providers"
	"github.com/gorazana/tenancy/routes"
)

//go:embed resources/lang/*.json
var lang embed.FS

//go:embed module.json
var packageManifest []byte

type packageDescriptor struct{ module.Module }

var _ module.StoreInspection = packageDescriptor{}

func (packageDescriptor) StoreInspector() (module.StoreInspector, error) {
	return retainedTableInspector()
}

func Module() module.Module {
	// The embedded directory is fixed and fs.Sub validates this literal path.
	catalogue, _ := fs.Sub(lang, "resources/lang")
	return packageDescriptor{module.New(packageManifest,
		&providers.TenancyProvider{Catalogue: catalogue, Permissions: Permissions(), Routes: []func(route.Router){routes.Web, routes.Api}},
		&providers.TenancyStoresProvider{},
		&providers.TenancyTenantsProvider{},
		&providers.TenancyOperationsProvider{},
		&providers.TenancyReadSourcesProvider{},
		&providers.TenancyDocumentVocabularyProvider{},
	)}
}
