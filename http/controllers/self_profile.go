package controllers

import (
	"errors"
	"os"

	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
)

const ProfileWorkspaceKey = "tenant-profile"
const selfProfilePath = "/settings/profile"
const selfProfileNamespace = "tenant_profile"

type SelfProfileController struct {
	Profiles usecases.SelfProfile
	Admin    *usecases.Administration
}

func (*SelfProfileController) authorize(ctx contractshttp.Context, ability string) contractshttp.Response {
	if _, ok := corecontracts.TenantScopeFrom(ctx); !ok {
		return corehttp.NotFoundResponse(ctx)
	}
	if _, err := corehttp.UserID(ctx); err != nil {
		return corehttp.UnauthorizedResponse(ctx, corehttp.ResponseOptions{Redirect: "/login", Namespace: "auth"})
	}
	if !facades.Gate(ctx).Allows(ability, nil) {
		return corehttp.ForbiddenResponse(ctx)
	}
	return nil
}

func (c *SelfProfileController) Show(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.profile.view"); denied != nil {
		return denied
	}
	profile, err := c.Profiles.Read(ctx)
	if err != nil {
		return c.failure(ctx, err, nil)
	}
	tenant, ok := middleware.Current(ctx)
	if !ok || tenant == nil {
		return corehttp.NotFoundResponse(ctx)
	}
	frame, err := corehttp.WorkspacePage(ctx, corehttp.WorkspacePageOptions{Title: "tenancy.profile", Active: ProfileWorkspaceKey, RecordVisit: true})
	if err != nil {
		return corehttp.WorkspaceFailure(ctx, err)
	}
	form := corehttp.PullForm(ctx, selfProfileNamespace)
	frame.Form = &form
	fields := profileProps(profile)
	for key, field := range map[string]*string{"contact": &fields.Contact, "motto": &fields.Motto, "phone": &fields.Phone, "email": &fields.Email, "website": &fields.Website, "address": &fields.Address, "city": &fields.City, "region": &fields.Region, "postal_code": &fields.PostalCode, "country": &fields.Country} {
		if value, ok := form.Old[key].(string); ok {
			*field = value
		}
	}
	logo := ""
	if profile.HasLogo() {
		logo = profile.HostLogoURL()
	}
	return corehttp.Page(ctx, "tenancy/tenant/Profile", props.SelfProfilePage{Name: tenant.Name, Path: "/settings", LogoURL: logo, Editable: facades.Gate(ctx).Allows("tenancy.profile.update", nil), Profile: profileProps(profile), ProfileForm: fields, ProfileEmpty: profile.Empty(), AddressLines: addressLines(profile)}, frame)
}

func (c *SelfProfileController) Update(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.profile.update"); denied != nil {
		return denied
	}
	in := requests.ParseProfile(ctx)
	saved, err := c.Profiles.Save(ctx, in)
	if err != nil {
		return c.failure(ctx, err, profileOld(saved))
	}
	return landlordDone(ctx, tr(ctx, "done_profile"), selfProfilePath)
}

func (c *SelfProfileController) UploadLogo(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.profile.update"); denied != nil {
		return denied
	}
	scope, _ := corecontracts.TenantScopeFrom(ctx)
	file, err := ctx.Request().File("logo")
	if err != nil {
		return c.failure(ctx, &usecases.ProfileError{Fields: map[string]string{"logo": tr(ctx, "choose_an_image_to_upload")}}, nil)
	}
	if size, err := file.Size(); err != nil || size > domain.MaxLogoBytes {
		return c.failure(ctx, &usecases.ProfileError{Fields: map[string]string{"logo": tr(ctx, "choose_an_image_of_up_to")}}, nil)
	}
	data, err := os.ReadFile(file.File())
	if err == nil {
		err = c.Admin.SetLogo(ctx, scope.TenantID, data)
	}
	if err != nil {
		return c.failure(ctx, err, nil)
	}
	return landlordDone(ctx, tr(ctx, "done_logo"), selfProfilePath)
}

func (c *SelfProfileController) RemoveLogo(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.profile.update"); denied != nil {
		return denied
	}
	scope, _ := corecontracts.TenantScopeFrom(ctx)
	if err := c.Admin.RemoveLogo(ctx, scope.TenantID); err != nil {
		return c.failure(ctx, err, nil)
	}
	return landlordDone(ctx, tr(ctx, "done_logo_removed"), selfProfilePath)
}

func profileOld(p domain.Profile) map[string]any {
	return map[string]any{"contact": p.Contact, "motto": p.Motto, "phone": p.Phone, "email": p.Email, "website": p.Website, "address": p.Address, "city": p.City, "region": p.Region, "postal_code": p.PostalCode, "country": p.Country}
}

func (*SelfProfileController) failure(ctx contractshttp.Context, err error, old map[string]any) contractshttp.Response {
	o := corehttp.ResponseOptions{Redirect: selfProfilePath, Namespace: selfProfileNamespace, Old: old}
	var invalid *usecases.ProfileError
	if errors.As(err, &invalid) {
		o.Errors = invalid.Fields
		return corehttp.ValidationResponse(ctx, o)
	}
	return corehttp.ErrorResponse(ctx, err, o)
}
