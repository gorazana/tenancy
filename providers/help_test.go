package providers

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"

	c "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

func TestHelpChecksRejectWrongActorScopeAndCancellation(t *testing.T) {
	for _, task := range helpDefinitions().Tasks {
		t.Run(task.Key, func(t *testing.T) {
			for _, test := range []struct {
				ctx   context.Context
				actor c.HelpActor
			}{
				{context.Background(), c.NewHelpActor(0, 0, task.Audience, append([]string{task.Ability}, task.RequiresAbilities...), []string{"tenancy"})},
				{context.Background(), c.NewHelpActor(1, 99, task.Audience, append([]string{task.Ability}, task.RequiresAbilities...), []string{"tenancy"})},
				{tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(2)), "synthetic"), c.NewHelpActor(1, 1, task.Audience, append([]string{task.Ability}, task.RequiresAbilities...), []string{"tenancy"})},
				{context.Background(), c.NewHelpActor(1, 0, task.Audience, append([]string{task.Ability}, task.RequiresAbilities...), nil)},
			} {
				done, err := task.Done(test.ctx, test.actor)
				if done || err == nil {
					t.Fatal("accepted foreign/missing scope or actor", done, err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if done, err := task.Done(ctx, c.NewHelpActor(1, 0, task.Audience, append([]string{task.Ability}, task.RequiresAbilities...), []string{"tenancy"})); done || err != context.Canceled {
				t.Fatal(done, err)
			}
			if task.Ability != "" {
				tenant := uint(1)
				ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(tenant)), "synthetic")
				if task.Audience == c.HelpPlatformOperator {
					tenant = 0
					ctx = context.Background()
				}
				if done, err := task.Done(ctx, c.NewHelpActor(1, tenant, task.Audience, nil, []string{"tenancy"})); done || err == nil {
					t.Fatal("accepted revoked ability")
				}
			}
		})
	}
}
func TestHelpCheckPreservesContextAndFailure(t *testing.T) {
	ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(7)), "synthetic")
	actor := c.NewHelpActor(3, 7, c.HelpMember, nil, []string{"tenancy"})
	calls := 0
	check := helpCheck(c.HelpMember, "", func(got context.Context, a c.HelpActor) (bool, error) {
		calls++
		if got != ctx || a.UserID() != 3 {
			t.Fatal("lost context or actor")
		}
		return true, nil
	})
	if done, err := check(ctx, actor); !done || err != nil || calls != 1 {
		t.Fatal(done, err, calls)
	}
}

func TestBrandingHelpUsesTenantProfileRouteAndAbility(t *testing.T) {
	definitions := helpDefinitions()
	foundGuide, foundArticle, foundTask := false, false, false
	for _, guide := range definitions.Guides {
		if guide.Key != "tenancy.branding" {
			continue
		}
		foundGuide = true
		if guide.Ability != "tenancy.profile.view" || guide.Realm != "tenant" || guide.Audience != c.HelpTenantAdmin || len(guide.Steps) != 1 || guide.Steps[0].Key != "review" || guide.Steps[0].Path != "/settings/profile" {
			t.Fatalf("branding guide does not match the tenant profile route: %+v", guide)
		}
	}
	for _, article := range definitions.Articles {
		if article.Key != "tenancy.branding" {
			continue
		}
		foundArticle = true
		if article.Ability != "tenancy.profile.view" || article.Realm != "tenant" || article.Audience != c.HelpTenantAdmin {
			t.Fatalf("branding article admission differs from its guide: %+v", article)
		}
		for _, locale := range []string{"en", "fr"} {
			body, err := fs.ReadFile(article.Body, locale+".md")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), "](/settings/profile)") || strings.Contains(string(body), "](/account)") {
				t.Fatalf("%s branding article does not link to the tenant profile", locale)
			}
		}
	}
	for _, task := range definitions.Tasks {
		if task.Key != "tenancy.branding" {
			continue
		}
		foundTask = true
		if task.Ability != "tenancy.profile.view" || task.Audience != c.HelpTenantAdmin || task.Href != "/settings/profile" || task.Guide != "tenancy.branding" || task.Done == nil {
			t.Fatalf("branding task does not match its guide: %+v", task)
		}
		ctx := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(7)), "synthetic")
		actor := c.NewHelpActor(3, 7, c.HelpTenantAdmin, []string{"settings.branding.update"}, []string{"tenancy", "settings"})
		if done, err := task.Done(ctx, actor); done || err == nil {
			t.Fatal("branding completion accepted the former Settings ability")
		}
	}
	if !foundGuide || !foundArticle || !foundTask {
		t.Fatal("branding must retain its registered guide, article and task")
	}
}

// The guide and article must describe HelpTenant's shared deterministic target,
// also exercised with two managed tenants by the composition fixture. The guide
// names the configured label through {tenantLabel}; article Markdown is not
// interpolated, so both must share the label-independent selection rule and the
// article must not fall back to developer vocabulary or a raw placeholder.
func TestDomainHelpDescribesChecklistSelectedTenant(t *testing.T) {
	rules := map[string]string{
		"en": "you manage that is not archived. The checklist follows this same entry for creation, domain and owner checks.",
		"fr": "la plus ancienne parmi celles que vous gérez et qui ne sont pas archivées. La liste de configuration suit cette même fiche pour les vérifications de création, de domaine et de responsable.",
	}
	for locale, rule := range rules {
		t.Run(locale, func(t *testing.T) {
			raw, err := os.ReadFile("../resources/lang/" + locale + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var messages map[string]string
			if err := json.Unmarshal(raw, &messages); err != nil {
				t.Fatal(err)
			}
			choose := messages["help_domain_choose"]
			if !strings.Contains(choose, rule) || !strings.Contains(choose, "{tenantLabel}") {
				t.Fatalf("domain guide omits the configured label or selected-tenant rule: %q", choose)
			}
			article, err := fs.ReadFile(helpArticles, "help_articles/domain/"+locale+".md")
			if err != nil {
				t.Fatal(err)
			}
			body := strings.ReplaceAll(string(article), "(/admin/tenants)", "")
			if !strings.Contains(body, rule) {
				t.Fatal("domain article and guide disagree on selected tenant")
			}
			if strings.Contains(strings.ToLower(body), "tenant") || strings.Contains(body, "{") {
				t.Fatalf("domain article exposes developer vocabulary or an uninterpolated placeholder: %q", body)
			}
			found := false
			for _, guide := range helpDefinitions().Guides {
				if guide.Key == "tenancy.domain" {
					found = len(guide.Steps) > 0 && guide.Steps[0].Body == "tenancy.help_domain_choose"
				}
			}
			if !found {
				t.Fatal("domain guide no longer uses the selected-tenant instruction")
			}
		})
	}
}
