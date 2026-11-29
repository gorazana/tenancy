package routes

import (
	"github.com/goravel/framework/contracts/route"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/http/middleware"
)

// Api registers landlord management and domain-scoped tenant JSON endpoints.
func Api() {
	controller, err := facades.Resolve[*controllers.Controller]("tenancy.controller")
	if err != nil {
		panic(err)
	}
	facades.Route().Middleware(middleware.Secure(), middleware.SingleManagement()).Group(func(router route.Router) {
		router.Get("/api/admin/tenants", controller.List)
		router.Post("/api/admin/tenants", controller.Create)
		router.Get("/api/admin/tenants/{id}", controller.Show)
		router.Post("/api/admin/tenants/{id}/domains", controller.Domain)
		router.Post("/api/admin/tenants/{id}/members", controller.Member)
		router.Patch("/api/admin/tenants/{id}/status", controller.Status)
		router.Post("/api/admin/tenants/{id}/transfer", controller.Transfer)
		router.Post("/api/admin/tenants/{id}/migrate", controller.Migrate)
	})
	facades.Route().Middleware(middleware.Secure(), middleware.SingleManagement()).Group(func(router route.Router) {
		router.Get("/api/admin/tenants/assigned", controller.Memberships)
		router.Post("/api/admin/tenants/selection", controller.Select)
	})
	facades.Route().Middleware(middleware.Secure()).Group(func(router route.Router) {
		router.Middleware(middleware.Scope()).Group(func(scoped route.Router) {
			scoped.Get("/api/workspace", controller.Current)
		})
	})
}
