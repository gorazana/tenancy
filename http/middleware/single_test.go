package middleware

import (
	"context"
	contractshttp "github.com/goravel/framework/contracts/http"
	mockshttp "github.com/goravel/framework/mocks/http"
	"github.com/gorazana/tenancy/domain"
	"testing"
)

func TestSingleHostRejectsMissingOrDifferentDefault(t *testing.T) {
	previousHosts, previousResolver := landlordDomains, hostResolver
	t.Cleanup(func() { landlordDomains, hostResolver = previousHosts, previousResolver })
	landlordDomains = func() []string { return []string{"admin.example.test"} }
	releases := 0
	hostResolver = func() (hostEnterer, error) {
		return func(ctx context.Context, host string) (context.Context, *domain.Tenant, func(), error) {
			return ctx, &domain.Tenant{ID: 7}, func() { releases++ }, nil
		}, nil
	}
	for _, id := range []uint{0, 8} {
		ctx, req := hostRequest(t, "tenant.example.test")
		req.EXPECT().AbortWithStatus(404).Once()
		DomainsFor(func() (string, uint) { return "single", id }).Handle(ctx)
	}
	if releases != 2 {
		t.Fatal("tenant locks not released")
	}
}

func TestSingleManagementExplicitRecoveryOnly(t *testing.T) {
	for _, tc := range []struct {
		mode, path, method string
		operator           bool
		status             int
	}{
		{"single", "/admin/tenants/7", "GET", false, 403},
		{"single", "/admin/tenants/8", "GET", true, 404},
		{"single", "/admin/tenants", "POST", true, 403},
		{"single", "/api/admin/tenants/selection", "POST", true, 403},
		{"single", "/admin/tenants/7/owner/password", "POST", true, 0},
		{"multi", "/admin/tenants", "POST", false, 0},
	} {
		ctx := mockshttp.NewContext(t)
		req := mockshttp.NewContextRequest(t)
		ctx.EXPECT().Request().Return(req)
		req.EXPECT().Path().Return(tc.path).Maybe()
		req.EXPECT().Method().Return(tc.method).Maybe()
		if tc.status == 0 {
			req.EXPECT().Next().Once()
		} else {
			req.EXPECT().AbortWithStatus(tc.status).Once()
		}
		singleManagement(func() string { return tc.mode }, func() uint { return 7 }, func(contractshttp.Context) bool { return tc.operator }).Handle(ctx)
	}
}
