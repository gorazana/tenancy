package controllers

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/goravel/framework/foundation"
	mocksconfig "github.com/goravel/framework/mocks/config"
	mocksfoundation "github.com/goravel/framework/mocks/foundation"
	mockshttp "github.com/goravel/framework/mocks/http"
	corecontracts "github.com/gorazana/core/contracts"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

type paginationRepository struct {
	contracts.AdministrationRepository
	page  contracts.TenantPage
	query contracts.TenantQuery
}

func (r *paginationRepository) SearchTenants(_ context.Context, query contracts.TenantQuery) (contracts.TenantPage, error) {
	r.query = query
	return r.page, nil
}

func (*paginationRepository) Tiers(context.Context) ([]domain.Tier, error) {
	return []domain.Tier{{Code: "standard", Name: "Standard"}}, nil
}

// Use the module's real messages and the shared configured-label projection,
// without importing or booting the Localisation module.
type paginationTranslator struct {
	corecontracts.Translator
	text Text
}

func (tr paginationTranslator) Text(ctx context.Context, key string, params map[string]any) string {
	defaults := corehttp.ProductLabelParams(ctx)
	maps.Copy(defaults, params)
	return tr.text(strings.TrimPrefix(key, "tenancy."), defaults)
}

func TestTenantListPaginationUsesConfiguredSingularAndPlural(t *testing.T) {
	original := foundation.App
	app := mocksfoundation.NewApplication(t)
	foundation.App = app
	t.Cleanup(func() { foundation.App = original })
	config := mocksconfig.NewConfig(t)
	config.EXPECT().GetString("app.name", "Starter").Return("Compass")
	config.EXPECT().GetString("app.tenant_label", "Organisation").Return("School")
	config.EXPECT().GetString("app.tenant_label_plural", "Organisations").Return("Schools")
	app.EXPECT().MakeConfig().Return(config)
	app.EXPECT().Make(corecontracts.SettingsReaderBinding).Return(nil, errors.New("not installed"))
	app.EXPECT().Make(corecontracts.TranslatorBinding).Return(paginationTranslator{text: english()}, nil)

	for _, tc := range []struct {
		name        string
		total, page int
		from, to    int64
		noun        string
	}{
		{name: "empty", total: 0, page: 1, noun: "Schools"},
		{name: "one", total: 1, page: 1, from: 1, to: 1, noun: "School"},
		{name: "many", total: 26, page: 2, from: 11, to: 20, noun: "Schools"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := mockshttp.NewContext(t)
			request := mockshttp.NewContextRequest(t)
			ctx.EXPECT().Request().Return(request)
			request.EXPECT().Query("q").Return(" Acme ")
			request.EXPECT().Query("status").Return("active")
			request.EXPECT().Query("tier").Return("standard")
			request.EXPECT().Query("page", "1").Return(strconv.Itoa(tc.page))
			request.EXPECT().Query("per_page").Return("10")
			repo := &paginationRepository{page: contracts.TenantPage{Total: tc.total, Page: tc.page, PerPage: 10}}
			if tc.total > 0 {
				repo.page.Tenants = []domain.Tenant{{ID: 17, Name: "Acme Example", Status: domain.StatusActive, TierCode: "standard", Connection: "sqlite"}}
			}
			controller := &LandlordController{admin: usecases.NewAdministration(repo, nil, nil), shared: "sqlite"}

			data, list, err := controller.tenantList(ctx, landlordView{})
			if err != nil {
				t.Fatal(err)
			}
			if list.Pagination.Noun != tc.noun {
				t.Errorf("paginator noun = %q, want configured %q", list.Pagination.Noun, tc.noun)
			}
			if data.Total != tc.total || list.Pagination.Count != int64(tc.total) || list.Pagination.From != tc.from || list.Pagination.To != tc.to || list.Pagination.Current != tc.page || list.Pagination.PerPage != 10 {
				t.Errorf("pagination data changed: %+v", list.Pagination)
			}
			wantQuery := contracts.TenantQuery{Search: "Acme", Status: "active", TierCode: "standard", Page: tc.page, PerPage: 10}
			if repo.query != wantQuery {
				t.Errorf("repository query = %+v, want %+v", repo.query, wantQuery)
			}
			if len(list.Rows) != len(data.Tenants) || (tc.total > 0 && (list.Rows[0].ID != 17 || list.Rows[0].Name != "Acme Example" || list.Rows[0].ViewURL != "/admin/tenants/17")) {
				t.Errorf("record projection changed: %+v", list.Rows)
			}
			if !maps.Equal(list.Pagination.Hidden, map[string]string{"q": "Acme", "status": "active", "tier": "standard"}) {
				t.Errorf("pagination filters changed: %+v", list.Pagination.Hidden)
			}
			if tc.page > 1 {
				want := tenantsPath + "?" + (url.Values{"page": {"1"}, "per_page": {"10"}, "q": {"Acme"}, "status": {"active"}, "tier": {"standard"}}).Encode()
				if list.Pagination.PreviousURL != want {
					t.Errorf("previous URL = %q, want %q", list.Pagination.PreviousURL, want)
				}
			}
		})
	}
}
