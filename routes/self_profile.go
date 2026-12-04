package routes

import (
	"github.com/goravel/framework/contracts/route"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/providers"
)

func selfProfile(router route.Router) {
	c, err := facades.Resolve[*controllers.SelfProfileController](providers.SelfProfileControllerBinding)
	if err != nil {
		panic(err)
	}
	router.Middleware(middleware.Secure()).Group(func(r route.Router) {
		r.Get("/settings/profile", c.Show).Name("tenancy.profile.show")
		r.Post("/settings/profile", c.Update).Name("tenancy.profile.update")
		r.Post("/settings/logo", c.UploadLogo).Name("tenancy.profile.logo")
		r.Post("/settings/logo/remove", c.RemoveLogo).Name("tenancy.profile.remove_logo")
	})
}
