package tenancymodule

import (
	"bytes"
	"embed"
	"io/fs"

	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/contracts/http"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/providers"
	"github.com/gorazana/tenancy/routes"
)

//go:embed resources/lang/*.json
var lang embed.FS

//go:embed module.json
var packageManifest []byte

type packageDescriptor struct{ module.Definition }

func (packageDescriptor) PackageManifestData() []byte { return bytes.Clone(packageManifest) }

func Module() module.Module {
	catalogue, err := fs.Sub(lang, "resources/lang")
	if err != nil {
		panic(err)
	}
	definition := module.Definition{
		Key: "tenancy", Catalogue: catalogueMetadata(), ConfigureFramework: config.Register,
		SensitiveContextKeys: middleware.LogContextKeys(),
		DiagnosticTables:     retainedTableInspector,
		BodyLimits:           map[string]int64{"POST /admin/tenants/*/logo": 3 << 20, "POST /settings/logo": 3 << 20},
		BeforeSession: func() []http.Middleware {
			return []http.Middleware{middleware.DomainsFor(func() (string, uint) { return config.OrganisationMode(), config.DefaultOrganisation() })}
		},
		Services: []foundation.ServiceProvider{
			&providers.TenancyProvider{Catalogue: catalogue, Permissions: Permissions(), Routes: []func(){routes.Web, routes.Api}},
			&providers.TenancyOperationsProvider{},
			&providers.TenancyReadSourcesProvider{},
			&providers.TenancyDocumentVocabularyProvider{},
		},
	}
	return packageDescriptor{definition}
}
