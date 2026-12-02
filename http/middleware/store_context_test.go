package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	ginengine "github.com/gin-gonic/gin"
	goravelgin "github.com/goravel/gin"
	"github.com/gorazana/core/authz/permissionset"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/requestcontext"
	"github.com/gorazana/core/requestmemo"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

func TestDomainsStoreSwitchReplacesEffectiveHTTPCaches(t *testing.T) {
	previousHosts, previousResolver := landlordDomains, hostResolver
	t.Cleanup(func() { landlordDomains, hostResolver = previousHosts, previousResolver })
	landlordDomains = func() []string { return []string{"admin.example.test"} }
	selected := "shared"
	releases := 0
	hostResolver = func() (hostEnterer, error) {
		return func(ctx context.Context, host string) (context.Context, *domain.Tenant, func(), error) {
			if host != "tenant.example.test" {
				t.Fatalf("resolved host = %q", host)
			}
			return ctx, &domain.Tenant{ID: 7, Connection: selected}, func() { releases++ }, nil
		}, nil
	}
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	engine, _ := ginengine.CreateTestContext(httptest.NewRecorder())
	engine.Request = httptest.NewRequestWithContext(parent, "GET", "http://tenant.example.test/profile", nil)
	ctx := goravelgin.NewContext(engine)
	corehttp.Correlation().Handle(ctx)
	middleware := Domains()
	middleware.Handle(ctx)
	before := requestcontext.Detach(ctx)
	load := func(value string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return value, nil }
	}
	if got, err := requestmemo.Load(ctx, requestmemo.KeyFor(ctx, "tenancy.profile", 19, ""), load("original")); err != nil || got != "original" {
		t.Fatalf("original HTTP profile = %q, %v", got, err)
	}
	if allowed, err := permissionset.From(ctx).Allows(ctx, 19, "tenancy.profile.edit", func(context.Context, uint) ([]string, error) {
		return []string{"tenancy.profile.edit"}, nil
	}); err != nil || !allowed {
		t.Fatalf("original HTTP grant = %v, %v", allowed, err)
	}

	selected = "isolated"
	middleware.Handle(ctx)
	if got, err := requestmemo.Load(ctx, requestmemo.KeyFor(ctx, "tenancy.profile", 19, ""), load("restored")); err != nil || got != "restored" {
		t.Errorf("HTTP store switch retained the original profile: %q, %v", got, err)
	}
	if allowed, err := permissionset.From(ctx).Allows(ctx, 19, "tenancy.profile.edit", func(context.Context, uint) ([]string, error) {
		return nil, nil
	}); err != nil || allowed {
		t.Errorf("HTTP store switch retained the original grant: %v, %v", allowed, err)
	}
	if got, _ := contracts.Store(ctx); got != "isolated" || scope.From(ctx).Tenant != 7 {
		t.Fatalf("HTTP scope/store = %+v/%q", scope.From(ctx), got)
	}
	if got, _ := contracts.Store(before); got != "shared" {
		t.Fatalf("detached snapshot changed physical store: %q", got)
	}
	if got, err := requestmemo.Load(before, requestmemo.KeyFor(before, "tenancy.profile", 19, ""), load("unexpected reload")); err != nil || got != "original" {
		t.Errorf("HTTP store switch changed its detached snapshot: %q, %v", got, err)
	}
	if releases != 2 {
		t.Fatalf("tenant lock released %d times, want 2", releases)
	}
	cancel()
	if ctx.Err() != context.Canceled || before.Err() != context.Canceled {
		t.Fatal("HTTP store selection or its detached snapshot lost cancellation")
	}
}
