package providers

import (
	"github.com/goravel/framework/contracts/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/usecases"
)

const SelfProfileControllerBinding = "tenancy.self_profile_controller"

var selfProfilePermissions = []security.Permission{
	{Name: "tenancy.profile.view", Label: "View the current tenant's profile"},
	{Name: "tenancy.profile.update", Label: "Update the current tenant's optional profile"},
}

func registerSelfProfile(app foundation.Application) {
	security.Declarations.Add(module.For(app, "tenancy"), selfProfilePermissions...)
	app.Singleton(SelfProfileControllerBinding, func(app foundation.Application) (any, error) {
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return nil, err
		}
		return &controllers.SelfProfileController{Profiles: usecases.SelfProfile{Profiles: admin}, Admin: admin}, nil
	})
}

func bootSelfProfile(registry corecontracts.WorkspaceRegistry) error {
	return registry.Register(corecontracts.WorkspaceApp{Key: controllers.ProfileWorkspaceKey, Name: "tenancy.profile", Icon: "profile", Group: "organisation", Tone: "secondary", Order: 21,
		Sections: []corecontracts.WorkspaceSection{{Key: "profile", Label: "tenancy.profile", Href: "/settings/profile", Glyph: "profile", Ability: "tenancy.profile.view"}}})
}
