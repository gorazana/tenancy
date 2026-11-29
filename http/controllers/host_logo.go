package controllers

import (
	contractshttp "github.com/goravel/framework/contracts/http"

	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/http/middleware"
)

// HostLogo serves the logo of the tenant the request host resolved to. It
// takes no tenant ID: landlord hosts and tenants without a logo get 404.
func (c *LandlordController) HostLogo(ctx contractshttp.Context) contractshttp.Response {
	tenant, ok := middleware.Current(ctx)
	if !ok || tenant == nil {
		return corehttp.NotFoundResponse(ctx)
	}
	data, mime, version, err := c.admin.VersionedLogo(ctx, tenant.ID)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	ctx.Response().Header("Cache-Control", hostLogoCacheControl(ctx.Request().Query("v"), version))
	ctx.Response().Header("X-Content-Type-Options", "nosniff")
	ctx.Response().Header("Content-Security-Policy", "default-src 'none'; sandbox")
	ctx.Response().Header("Content-Disposition", "inline")
	return ctx.Response().Data(contractshttp.StatusOK, mime, data)
}

// hostLogoCacheControl lets a browser keep the logo for a day only when the
// request names the current version (domain.Profile.HostLogoURL); a direct or
// stale URL is revalidated, so a replaced or removed logo is not kept.
func hostLogoCacheControl(requested, current string) string {
	if requested != "" && requested == current {
		return "public, max-age=86400"
	}
	return "no-cache"
}
