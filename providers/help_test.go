package providers

import (
	"bytes"
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"

	frameworkaccess "github.com/goravel/framework/auth/access"
	contractsaccess "github.com/goravel/framework/contracts/auth/access"

	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/ui"
)

func TestHelpItemsPreserveContentAndOwnedDestinations(t *testing.T) {
	f := newHelpFixture(t)
	items := ui.Help.All(f.registry)
	want := []struct{ key, title, route, path, permission, article string }{
		{"tenancy.create_tenant", "tenancy.help_create_tenant_title", "tenancy.tenants.create", "/admin/tenants/create", "tenancy.tenants.create", "create_tenant"},
		{"tenancy.domain", "tenancy.help_domain_title", "tenancy.tenants.index", "/admin/tenants", "tenancy.tenants.view", "domain"},
		{"tenancy.tier", "tenancy.help_tier_title", "tenancy.tiers.index", "/admin/tiers", "tenancy.tiers.view", "tier"},
		{"tenancy.owner", "tenancy.help_owner_title", "tenancy.tenants.index", "/admin/tenants", "tenancy.tenants.view", "owner"},
		{"tenancy.branding", "tenancy.help_branding_title", "tenancy.profile.show", "/settings/profile", "tenancy.profile.view", "branding"},
	}
	if len(items) != len(want) {
		t.Fatalf("Help items = %+v", items)
	}
	routes, err := corehttp.ClientRoutes(f.app)
	if err != nil {
		t.Fatal(err)
	}
	for i, expected := range want {
		t.Run(expected.key, func(t *testing.T) {
			item := items[i]
			if item.Key != expected.key || item.Title != expected.title || item.Route != expected.route {
				t.Fatalf("content declaration = %+v", item)
			}
			named, ok := routes[item.Route]
			if !ok || named.Owner != "tenancy" || named.Method != "GET" || named.Path != expected.path {
				t.Fatalf("Help destination = %+v, found=%v", named, ok)
			}
			rule, ok := pipeline.RouteRules.Get(f.registry, named.Method+" "+named.Path)
			if !ok || rule.Public || rule.AnyActor || rule.Permission != expected.permission {
				t.Fatalf("Help admission = %+v, found=%v", rule, ok)
			}
			for _, locale := range []string{"en", "fr"} {
				body, err := fs.ReadFile(item.Body, locale+".md")
				if err != nil {
					t.Fatal(err)
				}
				original, err := fs.ReadFile(helpArticles, "help_articles/"+expected.article+"/"+locale+".md")
				if err != nil || len(body) == 0 || !bytes.Equal(body, original) {
					t.Fatalf("%s article was lost or crossed: %v", locale, err)
				}
			}
		})
	}
}

func TestHelpVisibilityUsesDestinationPermissions(t *testing.T) {
	for _, test := range []struct {
		name       string
		tenant     scope.TenantID
		grants     map[string]bool
		beforeDeny bool
		want       []string
	}{
		{name: "no page permission"},
		{name: "managed spaces page", grants: map[string]bool{"tenancy.tenants.view": true}, want: []string{"tenancy.domain", "tenancy.owner"}},
		{name: "creation page", grants: map[string]bool{"tenancy.tenants.create": true}, want: []string{"tenancy.create_tenant"}},
		{name: "tiers page", grants: map[string]bool{"tenancy.tiers.view": true}, want: []string{"tenancy.tier"}},
		{name: "former write grants do not open pages", grants: map[string]bool{"tenancy.domains.create": true, "tenancy.tenants.update": true, "tenancy.tiers.create": true}},
		{name: "Gate Before remains authoritative", grants: map[string]bool{"tenancy.tenants.view": true}, beforeDeny: true},
		{name: "tenant actor cannot use platform pages", tenant: 7, grants: map[string]bool{"tenancy.tenants.view": true, "tenancy.tenants.create": true, "tenancy.tiers.view": true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newHelpFixture(t)
			controller := f.controller(t, helpGrants{test.tenant: {31: test.grants}}, func(_ context.Context, ability string, _ map[string]any) contractsaccess.Response {
				if test.beforeDeny && ability == "tenancy.tenants.view" {
					return frameworkaccess.NewDenyResponse("Additional verification is required.")
				}
				return nil
			})
			got := requestHelp(controller, helpContextFor(t, test.tenant, 31)).keys(t)
			if !slices.Equal(got, test.want) {
				t.Fatalf("visible Help = %v, want %v", got, test.want)
			}
		})
	}
}

func TestBrandingHelpUsesTenantProfileRouteAndAbility(t *testing.T) {
	f := newHelpFixture(t)
	item, found := ui.Help.Get(f.registry, "tenancy.branding")
	if !found || item.Route != "tenancy.profile.show" {
		t.Fatalf("branding item = %+v, found=%v", item, found)
	}
	for _, locale := range []string{"en", "fr"} {
		body, err := fs.ReadFile(item.Body, locale+".md")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "](/settings/profile)") || strings.Contains(string(body), "](/account)") {
			t.Fatalf("%s branding article does not link to the tenant profile", locale)
		}
	}
	grants := helpGrants{7: {31: {"settings.branding.update": true}}, 0: {31: {"tenancy.profile.view": true}}}
	controller := f.controller(t, grants, nil)
	if got := requestHelp(controller, helpContextFor(t, 7, 31)).keys(t); len(got) != 0 {
		t.Fatalf("former Settings grant admitted branding Help: %v", got)
	}
	grants[7][31]["tenancy.profile.view"] = true
	if got := requestHelp(controller, helpContextFor(t, 7, 31)).keys(t); !slices.Equal(got, []string{"tenancy.branding"}) {
		t.Fatalf("profile view did not admit branding Help: %v", got)
	}
	for _, tenant := range []scope.TenantID{0, 8} {
		if got := requestHelp(controller, helpContextFor(t, tenant, 31)).keys(t); len(got) != 0 {
			t.Fatalf("branding Help crossed its trusted tenant at %d: %v", tenant, got)
		}
	}
	if got := requestHelp(controller, helpContextFor(t, 7, 32)).keys(t); len(got) != 0 {
		t.Fatalf("branding Help crossed its actor: %v", got)
	}
}

func TestHelpUsesItsApplicationAndRechecksRevocation(t *testing.T) {
	first, second := newHelpFixture(t), newHelpFixture(t)
	grants := helpGrants{0: {31: {"tenancy.tenants.view": true}}}
	firstController := first.controller(t, grants, nil)
	secondController := second.controller(t, helpGrants{}, nil)
	ctx := helpContextFor(t, 0, 31)
	if got := requestHelp(firstController, ctx).keys(t); !slices.Equal(got, []string{"tenancy.domain", "tenancy.owner"}) {
		t.Fatalf("first application used another application's Gate: %v", got)
	}
	if got := requestHelp(secondController, ctx).keys(t); len(got) != 0 {
		t.Fatalf("Help leaked to another application: %v", got)
	}
	delete(grants[0][31], "tenancy.tenants.view")
	if got := requestHelp(firstController, ctx).keys(t); len(got) != 0 {
		t.Fatalf("revoked page permission exposed Help: %v", got)
	}
	first.app.Instance("core.modules", "invalid")
	first.app.Fresh("core.modules")
	response := requestHelp(firstController, ctx)
	if response.status != 503 || strings.Contains(string(response.body), "items") || strings.Contains(string(response.body), "tenancy.") {
		t.Fatalf("invalid owning registry exposed content or adopted another app: %d %s", response.status, response.body)
	}
}

func TestDomainHelpKeepsManualInstructions(t *testing.T) {
	for _, locale := range []string{"en", "fr"} {
		t.Run(locale, func(t *testing.T) {
			article, err := fs.ReadFile(helpArticles, "help_articles/domain/"+locale+".md")
			if err != nil {
				t.Fatal(err)
			}
			body := string(article)
			if !strings.Contains(body, "](/admin/tenants)") || !strings.Contains(body, "DNS") || !strings.Contains(body, "TLS") {
				t.Fatal("domain instructions or existing destination were lost")
			}
			for _, removed := range []string{"oldest", "la plus ancienne", "checklist", "liste de configuration"} {
				if strings.Contains(body, removed) {
					t.Fatalf("article still promises removed Help behavior: %q", removed)
				}
			}
			body = strings.ReplaceAll(body, "(/admin/tenants)", "")
			if strings.Contains(strings.ToLower(body), "tenant") || strings.Contains(body, "{") {
				t.Fatalf("article exposes developer vocabulary or a raw placeholder: %q", body)
			}
		})
	}
}

func TestHelpRejectsAnAnonymousRequest(t *testing.T) {
	f := newHelpFixture(t)
	response := requestHelp(f.controller(t, helpGrants{}, nil), helpContextFor(t, 0, 0))
	if response.status != 401 || strings.Contains(string(response.body), "items") {
		t.Fatalf("anonymous request exposed Help: %d %s", response.status, response.body)
	}
}
