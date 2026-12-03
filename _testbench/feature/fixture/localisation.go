package fixture

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/i18n"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/workspace/domain"
)

// Localisation reads the installed modules' real catalogues. These feature tests
// need catalogue text and request language without the optional administration,
// tenant overrides, or regional-preference storage owned by Localisation.
type Localisation struct {
	messages map[string]map[string]string
	locales  []string
}

var (
	_ corecontracts.Translator         = (*Localisation)(nil)
	_ corecontracts.OptionalTranslator = (*Localisation)(nil)
	_ corecontracts.LocaleResolver     = (*Localisation)(nil)
)

func InstallLocalisation(t *testing.T, app foundation.Application) {
	t.Helper()
	registry, err := module.Of(app)
	if err != nil {
		t.Fatal(err)
	}
	localisation := &Localisation{messages: make(map[string]map[string]string)}
	for _, catalogue := range i18n.Catalogues.All(registry) {
		files, err := fs.ReadDir(catalogue.Files, ".")
		if err != nil {
			t.Fatalf("read %s catalogue: %v", catalogue.Namespace, err)
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			data, err := fs.ReadFile(catalogue.Files, file.Name())
			if err != nil {
				t.Fatal(err)
			}
			var messages map[string]string
			if err := json.Unmarshal(data, &messages); err != nil {
				t.Fatalf("decode %s/%s: %v", catalogue.Namespace, file.Name(), err)
			}
			locale := strings.TrimSuffix(file.Name(), ".json")
			if localisation.messages[locale] == nil {
				localisation.messages[locale] = make(map[string]string)
			}
			for key, value := range messages {
				localisation.messages[locale][catalogue.Namespace+"."+key] = value
			}
		}
	}
	if len(localisation.messages[corecontracts.BaseLocale]) == 0 {
		t.Fatal("feature fixture requires the registered base catalogues")
	}
	for locale := range localisation.messages {
		localisation.locales = append(localisation.locales, locale)
	}
	sort.Strings(localisation.locales)
	app.Singleton(corecontracts.TranslatorBinding, func(foundation.Application) (any, error) { return localisation, nil })
	app.Singleton(corecontracts.LocaleResolverBinding, func(foundation.Application) (any, error) { return localisation, nil })
}

func (l *Localisation) locale(ctx context.Context) string {
	if locale := scope.From(ctx).Locale; locale != "" && l.messages[locale] != nil {
		return locale
	}
	if request, ok := ctx.(contractshttp.Context); ok {
		for _, choice := range strings.Split(request.Request().Header("Accept-Language"), ",") {
			locale, _, _ := strings.Cut(strings.TrimSpace(choice), ";")
			if l.messages[locale] != nil {
				return locale
			}
			base, _, _ := strings.Cut(locale, "-")
			if l.messages[base] != nil {
				return base
			}
		}
	}
	return corecontracts.BaseLocale
}

func (l *Localisation) Resolve(ctx context.Context) corecontracts.Regional {
	defaults := domain.DefaultWorkspaceSettings()
	locale := l.locale(ctx)
	return corecontracts.Regional{Locale: locale, TimeZone: defaults.TimeZone, DateFormat: defaults.DateFormat, NumberFormat: locale, WeekStart: defaults.WeekStart}
}

func (l *Localisation) Locales(context.Context) []string {
	return append([]string(nil), l.locales...)
}

func (l *Localisation) Messages(ctx context.Context, namespaces ...string) map[string]string {
	result := make(map[string]string)
	for _, locale := range []string{corecontracts.BaseLocale, l.locale(ctx)} {
		for key, value := range l.messages[locale] {
			for _, namespace := range namespaces {
				if strings.HasPrefix(key, namespace+".") {
					result[key] = value
					break
				}
			}
		}
	}
	return result
}

func (l *Localisation) template(locale, key string) (string, bool) {
	if value, ok := l.messages[locale][key]; ok {
		return value, true
	}
	value, ok := l.messages[corecontracts.BaseLocale][key]
	return value, ok
}

func (l *Localisation) Lookup(ctx context.Context, key string, params map[string]any) (string, bool) {
	locale := l.locale(ctx)
	template, found := l.template(locale, key)
	if count, ok := params["count"]; ok {
		suffix := ".other"
		if number, err := strconv.ParseFloat(fmt.Sprint(count), 64); err == nil && number == 1 {
			suffix = ".one"
		}
		if plural, ok := l.template(locale, key+suffix); ok {
			template, found = plural, true
		}
	}
	if !found {
		return "", false
	}
	values := map[string]any{
		"productName":       facades.Config().GetString("app.name"),
		"tenantLabel":       facades.Config().GetString("app.tenant_label", "Organisation"),
		"tenantLabelPlural": facades.Config().GetString("app.tenant_label_plural", "Organisations"),
	}
	for name, value := range params {
		values[name] = value
	}
	replacements := make([]string, 0, len(values)*2)
	for name, value := range values {
		replacements = append(replacements, "{"+name+"}", fmt.Sprint(value))
	}
	return strings.NewReplacer(replacements...).Replace(template), true
}

func (l *Localisation) Text(ctx context.Context, key string, params map[string]any) string {
	if text, ok := l.Lookup(ctx, key, params); ok {
		return text
	}
	return key
}
