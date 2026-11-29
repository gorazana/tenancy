package providers

import (
	"context"
	"embed"
	"io/fs"
	c "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/module"
)

//go:embed help_articles/*/*.md
var helpArticles embed.FS

func helpDefinitions() c.HelpDefinitions {
	d := c.HelpDefinitions{}
	d.Guides = append(d.Guides, c.HelpGuide{Key: "tenancy.create_tenant", Module: "tenancy", Ability: "tenancy.tenants.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_create_tenant_title", Steps: []c.HelpStep{
		{Key: "save", Path: "/admin/tenants/create", Title: "tenancy.help_create_tenant_title", Body: "tenancy.help_create_tenant_save", Placement: "auto", Advance: "submit"},
	}})
	bodycreate_tenant, _ := fs.Sub(helpArticles, "help_articles/create_tenant")
	d.Articles = append(d.Articles, c.HelpArticle{Key: "tenancy.create_tenant", Module: "tenancy", Ability: "tenancy.tenants.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_create_tenant_title", Summary: "tenancy.help_create_tenant_body", Body: bodycreate_tenant, Keywords: []string{"Create a tenant", "Créer une organisation"}})
	d.Tasks = append(d.Tasks, c.HelpTask{Key: "tenancy.create_tenant", Ability: "tenancy.tenants.create", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_create_tenant_title", Body: "tenancy.help_create_tenant_body", Href: "/admin/tenants/create", Guide: "tenancy.create_tenant", Order: 10, Done: helpCheck(c.HelpAudience("platform_operator"), "tenancy.tenants.create", helpTenant)})
	d.Guides = append(d.Guides, c.HelpGuide{Key: "tenancy.domain", RequiresAbilities: []string{"tenancy.tenants.view"}, Module: "tenancy", Ability: "tenancy.domains.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_domain_title", Steps: []c.HelpStep{
		{Key: "choose", Path: "/admin/tenants", Title: "tenancy.help_domain_title", Body: "tenancy.help_domain_choose", Placement: "auto", Advance: "navigate"},
		{Key: "tabs", Path: "/admin/tenants/:id", Title: "tenancy.help_domain_title", Body: "tenancy.help_domain_tabs", Placement: "auto", Advance: "navigate"},
		{Key: "save", Path: "/admin/tenants/:id?tab=domains", Title: "tenancy.help_domain_title", Body: "tenancy.help_domain_save", Placement: "auto", Advance: "submit"},
	}})
	bodydomain, _ := fs.Sub(helpArticles, "help_articles/domain")
	d.Articles = append(d.Articles, c.HelpArticle{Key: "tenancy.domain", RequiresAbilities: []string{"tenancy.tenants.view"}, Module: "tenancy", Ability: "tenancy.domains.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_domain_title", Summary: "tenancy.help_domain_body", Body: bodydomain, Keywords: []string{"Assign a domain", "Attribuer un domaine"}})
	d.Tasks = append(d.Tasks, c.HelpTask{Key: "tenancy.domain", RequiresAbilities: []string{"tenancy.tenants.view"}, Ability: "tenancy.domains.create", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_domain_title", Body: "tenancy.help_domain_body", Href: "/admin/tenants", Guide: "tenancy.domain", Order: 20, Done: helpCheck(c.HelpAudience("platform_operator"), "tenancy.domains.create", helpDomain)})
	d.Guides = append(d.Guides, c.HelpGuide{Key: "tenancy.tier", RequiresAbilities: []string{"tenancy.tiers.view"}, Module: "tenancy", Ability: "tenancy.tiers.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_tier_title", Steps: []c.HelpStep{
		{Key: "save", Path: "/admin/tiers?new=1", Title: "tenancy.help_tier_title", Body: "tenancy.help_tier_save", Placement: "auto", Advance: "submit"},
	}})
	bodytier, _ := fs.Sub(helpArticles, "help_articles/tier")
	d.Articles = append(d.Articles, c.HelpArticle{Key: "tenancy.tier", RequiresAbilities: []string{"tenancy.tiers.view"}, Module: "tenancy", Ability: "tenancy.tiers.create", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_tier_title", Summary: "tenancy.help_tier_body", Body: bodytier, Keywords: []string{"Create a tier", "Créer un niveau"}})
	d.Tasks = append(d.Tasks, c.HelpTask{Key: "tenancy.tier", RequiresAbilities: []string{"tenancy.tiers.view"}, Ability: "tenancy.tiers.create", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_tier_title", Body: "tenancy.help_tier_body", Href: "/admin/tiers?new=1", Guide: "tenancy.tier", Order: 50, Done: helpCheck(c.HelpAudience("platform_operator"), "tenancy.tiers.create", helpTier)})
	d.Guides = append(d.Guides, c.HelpGuide{Key: "tenancy.owner", RequiresAbilities: []string{"tenancy.tenants.view"}, Module: "tenancy", Ability: "tenancy.tenants.update", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_owner_title", Steps: []c.HelpStep{
		{Key: "choose", Path: "/admin/tenants", Title: "tenancy.help_owner_title", Body: "tenancy.help_owner_choose", Placement: "auto", Advance: "navigate"},
		{Key: "tabs", Path: "/admin/tenants/:id", Title: "tenancy.help_owner_title", Body: "tenancy.help_owner_tabs", Placement: "auto", Advance: "navigate"},
		{Key: "save", Path: "/admin/tenants/:id?tab=people", Title: "tenancy.help_owner_title", Body: "tenancy.help_owner_save", Placement: "auto", Advance: "submit"},
	}})
	bodyowner, _ := fs.Sub(helpArticles, "help_articles/owner")
	d.Articles = append(d.Articles, c.HelpArticle{Key: "tenancy.owner", RequiresAbilities: []string{"tenancy.tenants.view"}, Module: "tenancy", Ability: "tenancy.tenants.update", Realm: "platform", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_owner_title", Summary: "tenancy.help_owner_body", Body: bodyowner, Keywords: []string{"Create the tenant owner", "Créer le responsable de l’organisation"}})
	d.Tasks = append(d.Tasks, c.HelpTask{Key: "tenancy.owner", RequiresAbilities: []string{"tenancy.tenants.view"}, Ability: "tenancy.tenants.update", Audience: c.HelpAudience("platform_operator"), Title: "tenancy.help_owner_title", Body: "tenancy.help_owner_body", Href: "/admin/tenants", Guide: "tenancy.owner", Order: 30, Done: helpCheck(c.HelpAudience("platform_operator"), "tenancy.tenants.update", helpOwner)})
	d.Guides = append(d.Guides, c.HelpGuide{Key: "tenancy.branding", Module: "tenancy", Ability: "tenancy.profile.view", Realm: "tenant", Audience: c.HelpTenantAdmin, Title: "tenancy.help_branding_title", Steps: []c.HelpStep{
		{Key: "review", Path: "/settings/profile", Title: "tenancy.help_branding_title", Body: "tenancy.help_branding_review", Placement: "auto", Advance: "next"},
	}})
	bodyBranding, _ := fs.Sub(helpArticles, "help_articles/branding")
	d.Articles = append(d.Articles, c.HelpArticle{Key: "tenancy.branding", Module: "tenancy", Ability: "tenancy.profile.view", Realm: "tenant", Audience: c.HelpTenantAdmin, Title: "tenancy.help_branding_title", Summary: "tenancy.help_branding_body", Body: bodyBranding, Keywords: []string{"name", "logo", "nom"}})
	d.Tasks = append(d.Tasks, c.HelpTask{Key: "tenancy.branding", Ability: "tenancy.profile.view", Audience: c.HelpTenantAdmin, Title: "tenancy.help_branding_title", Body: "tenancy.help_branding_body", Href: "/settings/profile", Guide: "tenancy.branding", Order: 10, Done: helpCheck(c.HelpTenantAdmin, "tenancy.profile.view", helpBranding)})
	for i := range d.Tasks {
		task := d.Tasks[i]
		original := task.Done
		required := append([]string{task.Ability}, task.RequiresAbilities...)
		d.Tasks[i].Done = func(ctx context.Context, a c.HelpActor) (bool, error) {
			if err := a.CheckContext(ctx, "tenancy", task.Audience, required...); err != nil {
				return false, err
			}
			return original(ctx, a)
		}
	}

	return d
}

func registerHelp() { module.Help("tenancy", helpDefinitions()) }

// Each callback rechecks its immutable authorization snapshot and detached scope
// before asking its owner for data. Errors remain pending in the Help service.
func helpCheck(audience c.HelpAudience, ability string, check func(context.Context, c.HelpActor) (bool, error)) func(context.Context, c.HelpActor) (bool, error) {
	return func(ctx context.Context, a c.HelpActor) (bool, error) {
		if err := a.CheckContext(ctx, "tenancy", audience, ability); err != nil {
			return false, err
		}
		return check(ctx, a)
	}
}
