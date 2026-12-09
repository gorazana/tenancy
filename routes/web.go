package routes

import (
	"github.com/goravel/framework/contracts/route"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/http/middleware"
)

// Web registers landlord-only tenant management pages and the tenant host's
// public logo.
func Web(router route.Router) {
	selfProfile(router)
	c, err := facades.Resolve[*controllers.LandlordController]("tenancy.landlord_controller")
	if err != nil {
		panic(err)
	}
	router.Middleware(middleware.Secure()).Group(func(r route.Router) {
		r.Get(domain.HostLogoPath, c.HostLogo).Name("tenancy.host_logo")
	})
	router.Middleware(middleware.Secure(), middleware.SingleManagement()).Group(func(r route.Router) {
		r.Get("/admin/tenants", c.Tenants).Name("tenancy.tenants.index")
		r.Get("/admin/tenants/create", c.CreateTenant).Name("tenancy.tenants.create")
		r.Post("/admin/tenants", c.StoreTenant).Name("tenancy.tenants.store")
		r.Get("/admin/tenants/{id}", c.ShowTenant).Name("tenancy.tenants.show")
		r.Get("/admin/tenants/{id}/edit", c.EditTenant).Name("tenancy.tenants.edit")
		r.Post("/admin/tenants/{id}", c.UpdateTenant).Name("tenancy.tenants.update")
		r.Post("/admin/tenants/{id}/owner/invitation", c.InviteTenantOwner).Name("tenancy.tenants.owner_invitation")
		r.Post("/admin/tenants/{id}/owner/invitation/renew", c.RenewTenantOwnerInvitation).Name("tenancy.tenants.owner_invitation_renew")
		r.Post("/admin/tenants/{id}/owner/invitation/withdraw", c.WithdrawTenantOwnerInvitation).Name("tenancy.tenants.owner_invitation_withdraw")
		r.Post("/admin/tenants/{id}/owner/reset", c.SendTenantOwnerReset).Name("tenancy.tenants.owner_reset")
		r.Post("/admin/tenants/{id}/owner/reset/cancel", c.CancelTenantOwnerReset).Name("tenancy.tenants.owner_reset_cancel")
		r.Post("/admin/tenants/{id}/profile", c.UpdateProfile).Name("tenancy.tenants.profile")
		r.Get("/admin/tenants/{id}/logo", c.Logo).Name("tenancy.logos.show")
		r.Post("/admin/tenants/{id}/logo", c.UploadLogo).Name("tenancy.logos.store")
		r.Post("/admin/tenants/{id}/logo/remove", c.RemoveLogo).Name("tenancy.logos.delete")
		r.Post("/admin/tenants/{id}/archive", c.ArchiveTenant).Name("tenancy.tenants.archive")
		r.Post("/admin/tenants/{id}/restore", c.RestoreTenant).Name("tenancy.tenants.restore")
		r.Post("/admin/tenants/{id}/status", c.TenantStatus).Name("tenancy.tenants.status")
		r.Post("/admin/tenants/{id}/domains", c.AddTenantDomain).Name("tenancy.domains.store")
		r.Post("/admin/tenants/{id}/domains/remove", c.RemoveTenantDomain).Name("tenancy.domains.delete")
		r.Post("/admin/tenants/{id}/domains/primary", c.MakePrimaryTenantDomain).Name("tenancy.domains.primary")
		r.Post("/admin/tenants/{id}/migrate", c.MigrateTenant).Name("tenancy.tenants.migrate")
		r.Post("/admin/tenants/{id}/transfer", c.TransferTenant).Name("tenancy.tenants.transfer")
		r.Get("/admin/tiers", c.Tiers).Name("tenancy.tiers.index")
		r.Post("/admin/tiers", c.StoreTier).Name("tenancy.tiers.store")
		r.Post("/admin/tiers/{code}", c.UpdateTier).Name("tenancy.tiers.update")
		r.Post("/admin/tiers/{code}/delete", c.DeleteTier).Name("tenancy.tiers.delete")
	})
}
