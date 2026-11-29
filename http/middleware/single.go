package middleware

import (
	contractshttp "github.com/goravel/framework/contracts/http"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/config"
	"strconv"
	"strings"
)

// SingleManagement protects all platform organisation management routes,
// including directly requested URLs. Existing controllers still enforce the
// individual action permission and audit the underlying operation.
func SingleManagement() contractshttp.Middleware {
	return singleManagement(config.OrganisationMode, config.DefaultOrganisation, func(ctx contractshttp.Context) bool {
		_, err := corehttp.LandlordUserID(ctx)
		return err == nil && Allowed(ctx, "tenancy.tenants.view")
	})
}

func singleManagement(readMode func() string, defaultID func() uint, operator func(contractshttp.Context) bool) contractshttp.Middleware {
	return handler{signature: "tenancy.single_management", handle: func(ctx contractshttp.Context) {
		mode := readMode()
		if mode == "multi" {
			ctx.Request().Next()
			return
		}
		if mode != "single" {
			ctx.Request().AbortWithStatus(503)
			return
		}
		path := ctx.Request().Path()
		if path == "/admin/tenants/create" || (ctx.Request().Method() == "POST" && (path == "/admin/tenants" || path == "/api/admin/tenants")) || path == "/api/admin/tenants/selection" || path == "/api/admin/tenants/assigned" {
			ctx.Request().AbortWithStatus(403)
			return
		}
		if !operator(ctx) {
			ctx.Request().AbortWithStatus(403)
			return
		}
		if defaultID() == 0 {
			ctx.Request().AbortWithStatus(404)
			return
		}
		prefix := "/admin/tenants/"
		if strings.HasPrefix(path, "/api/") {
			prefix = "/api/admin/tenants/"
		}
		if strings.HasPrefix(path, prefix) {
			raw, _, _ := strings.Cut(strings.TrimPrefix(path, prefix), "/")
			id, err := strconv.ParseUint(raw, 10, strconv.IntSize)
			if err != nil || id == 0 || uint(id) != defaultID() {
				ctx.Request().AbortWithStatus(404)
				return
			}
		}
		ctx.Request().Next()
	}}
}
