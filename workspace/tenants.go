// Package workspace adapts tenant memberships to the core workspace shell's
// tenant switcher, without the core importing the tenant module.
package workspace

import (
	"context"
	"errors"
	"strconv"
	"time"

	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/usecases"
)

var errNoSession = errors.New("an HTTP request with a session is required")

type Tenants struct {
	Single  bool
	manage  *usecases.Manage
	resolve *usecases.Resolve
	origin  domain.PublicOrigin
}

var _ corecontracts.WorkspaceTenants = (*Tenants)(nil)

func NewTenants(manage *usecases.Manage, resolve *usecases.Resolve, config domain.PublicOriginConfig) *Tenants {
	return &Tenants{manage: manage, resolve: resolve, origin: domain.NewPublicOrigin(config)}
}

// ForUser lists available primary-domain destinations for explicit landlord
// associations. A tenant account only names its current host: a matching
// numeric user ID never connects it to a landlord operator or another tenant.
func (s *Tenants) ForUser(ctx context.Context, userID uint) ([]corecontracts.WorkspaceTenant, error) {
	if s.Single {
		return nil, nil
	}
	if scope := kernelscope.From(ctx); scope.Tenant != 0 {
		tenant, err := s.manage.Get(ctx, uint(scope.Tenant))
		if err != nil {
			return nil, err
		}
		return []corecontracts.WorkspaceTenant{{ID: tenant.ID, Name: tenant.Name, Current: true}}, nil
	}
	if !s.origin.Valid() {
		return nil, errs.New(errs.Unavailable, "tenancy.urls.unavailable", "core.errors.unavailable")
	}
	memberships, err := s.manage.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(memberships))
	now := time.Now()
	for _, tenant := range memberships {
		if tenant.CheckAccessAt(now) == nil {
			ids = append(ids, tenant.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	// One metadata read for all eligible associations, never per-entry queries.
	domains, err := s.manage.Domains(ctx, ids...)
	if err != nil {
		return nil, err
	}
	selected := selection(ctx)
	tenants := make([]corecontracts.WorkspaceTenant, 0, len(memberships))
	for _, tenant := range memberships {
		if tenant.CheckAccessAt(now) != nil {
			continue
		}
		href, err := s.origin.URL(domain.PrimaryHost(domains[tenant.ID]), "/dashboard")
		if err != nil {
			continue
		}
		// Use the configured public scheme and port (including local dev
		// ports). No request host, forwarded header, return path, account ID or
		// credential is carried to the destination. Its middleware and guard
		// independently resolve the host and require its own sign-in.
		tenants = append(tenants, corecontracts.WorkspaceTenant{ID: tenant.ID, Name: tenant.Name, Current: tenant.ID == selected, Href: href})
	}
	return tenants, nil
}

// Select verifies membership through Resolve.Enter, exactly as the tenant
// selection API does, then stores the choice in the landlord session.
func (s *Tenants) Select(ctx context.Context, userID, tenantID uint) error {
	if s.Single {
		return domain.ErrForbidden
	}
	if scope := kernelscope.From(ctx); scope.Tenant != 0 {
		if uint(scope.Tenant) == tenantID {
			return nil
		}
		return domain.ErrForbidden
	}
	request, ok := ctx.(contractshttp.Context)
	if !ok || request == nil || !request.Request().HasSession() {
		return errNoSession
	}
	tenant, release, err := s.resolve.Enter(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	defer release()
	request.Request().Session().Put(middleware.SelectionKey, strconv.FormatUint(uint64(tenant.ID), 10))
	return nil
}

func selection(ctx context.Context) uint {
	request, ok := ctx.(contractshttp.Context)
	if !ok || request == nil || !request.Request().HasSession() {
		return 0
	}
	value, _ := request.Request().Session().Get(middleware.SelectionKey).(string)
	id, err := strconv.ParseUint(value, 10, strconv.IntSize)
	if err != nil {
		return 0
	}
	return uint(id)
}

// TenantInsights adds platform tenant totals to the Home overview for
// operators who may view the tenant directory.
type TenantInsights struct {
	admin *usecases.Administration
	// text renders catalogue keys with parameters (core/http.Text).
	text func(ctx context.Context, key string, params map[string]any) string
}

func NewTenantInsights(admin *usecases.Administration, text func(ctx context.Context, key string, params map[string]any) string) *TenantInsights {
	return &TenantInsights{admin: admin, text: text}
}

func (i *TenantInsights) Metrics(ctx context.Context) ([]corecontracts.WorkspaceMetric, error) {
	all, err := i.admin.List(ctx, usecases.TenantQuery{Page: 1, PerPage: 1, Ordinary: true})
	if err != nil {
		return nil, err
	}
	active, err := i.admin.List(ctx, usecases.TenantQuery{Status: domain.StatusActive, Page: 1, PerPage: 1, Ordinary: true})
	if err != nil {
		return nil, err
	}
	hint := "tenancy.insight_active"
	if i.text != nil {
		hint = i.text(ctx, hint, map[string]any{"count": active.Total})
	}
	return []corecontracts.WorkspaceMetric{{Label: "tenancy.insight_tenants", Value: strconv.Itoa(all.Total), Hint: hint, Icon: "tenants", Href: "/admin/tenants", Order: 5}}, nil
}

func (*TenantInsights) Updates(context.Context, int) ([]corecontracts.WorkspaceUpdate, error) {
	return nil, nil
}
