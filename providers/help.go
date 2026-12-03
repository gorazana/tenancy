package providers

import (
	"embed"
	"io/fs"

	"github.com/goravel/framework/contracts/foundation"

	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/ui"
)

//go:embed help_articles/*/*.md
var helpArticles embed.FS

func registerHelp(app foundation.Application) {
	create, _ := fs.Sub(helpArticles, "help_articles/create_tenant")
	domain, _ := fs.Sub(helpArticles, "help_articles/domain")
	tier, _ := fs.Sub(helpArticles, "help_articles/tier")
	owner, _ := fs.Sub(helpArticles, "help_articles/owner")
	branding, _ := fs.Sub(helpArticles, "help_articles/branding")
	registrar := module.For(app, "tenancy")
	ui.Help.Add(registrar,
		ui.HelpItem{Key: "tenancy.create_tenant", Title: "tenancy.help_create_tenant_title", Body: create, Route: "tenancy.tenants.create"},
		ui.HelpItem{Key: "tenancy.domain", Title: "tenancy.help_domain_title", Body: domain, Route: "tenancy.tenants.index"},
		ui.HelpItem{Key: "tenancy.tier", Title: "tenancy.help_tier_title", Body: tier, Route: "tenancy.tiers.index"},
		ui.HelpItem{Key: "tenancy.owner", Title: "tenancy.help_owner_title", Body: owner, Route: "tenancy.tenants.index"},
		ui.HelpItem{Key: "tenancy.branding", Title: "tenancy.help_branding_title", Body: branding, Route: "tenancy.profile.show"},
	)
	ui.RouteKeys.Add(registrar,
		ui.RouteKey{Key: "tenancy.tenants.create", Route: "tenancy.tenants.create"},
		ui.RouteKey{Key: "tenancy.tenants.index", Route: "tenancy.tenants.index"},
		ui.RouteKey{Key: "tenancy.tiers.index", Route: "tenancy.tiers.index"},
		ui.RouteKey{Key: "tenancy.profile.show", Route: "tenancy.profile.show"},
	)
	pipeline.RouteRules.Add(registrar,
		pipeline.RouteRule{Method: "GET", Path: "/admin/tenants/create", Permission: "tenancy.tenants.create"},
		pipeline.RouteRule{Method: "GET", Path: "/admin/tenants", Permission: "tenancy.tenants.view"},
		pipeline.RouteRule{Method: "GET", Path: "/admin/tiers", Permission: "tenancy.tiers.view"},
		pipeline.RouteRule{Method: "GET", Path: "/settings/profile", Permission: "tenancy.profile.view"},
	)
}
