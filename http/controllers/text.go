package controllers

import (
	"context"

	corehttp "github.com/gorazana/core/http"
)

// Text shows a "tenancy.*" catalogue text; pure page builders receive one so
// they stay independent of the request.
type Text func(key string, params map[string]any) string

// textFor translates for the request's reader.
func textFor(ctx context.Context) Text {
	return func(key string, params map[string]any) string {
		return corehttp.Text(ctx, "tenancy."+key, params)
	}
}

// tr is textFor(ctx) for one text.
func tr(ctx context.Context, key string, params ...map[string]any) string {
	var values map[string]any
	if len(params) > 0 {
		values = params[0]
	}
	return textFor(ctx)(key, values)
}

// tenantPageTitle keeps the record title as supplied and resolves the
// workspace name for this request, including its configured everyday label.
func tenantPageTitle(ctx context.Context, title string) string {
	return title + " · " + tr(ctx, "app_name")
}
