package middleware

import (
	"testing"

	contractshttp "github.com/goravel/framework/contracts/http"
	mockshttp "github.com/goravel/framework/mocks/http"
)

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
