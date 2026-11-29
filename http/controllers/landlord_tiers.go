package controllers

import (
	"strings"

	contractshttp "github.com/goravel/framework/contracts/http"
	"net/url"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
)

const tierPath = "/admin/tiers"

func (c *LandlordController) Tiers(ctx contractshttp.Context) contractshttp.Response {
	frame, view, denied := c.open(ctx, "tenancy.tiers.view", tr(ctx, "tiers_and_plans"), "tiers")
	if denied != nil {
		return denied
	}
	tiers, err := c.admin.Tiers(ctx)
	if err != nil {
		return landlordFailure(ctx, err, "/dashboard", nil)
	}
	editing := ctx.Request().Query("edit")
	var tier *domain.Tier
	if editing != "" {
		if _, denied := c.actor(ctx, "tenancy.tiers.update"); denied != nil {
			return denied
		}
		for i := range tiers {
			if tiers[i].Code == editing {
				tier = &tiers[i]
			}
		}
		if tier == nil {
			return corehttp.NotFoundResponse(ctx)
		}
	}
	// With several placement servers, each tier names where its tenants' new
	// isolated databases are created (operators can still choose per tenant).
	var servers []props.ServerOption
	tierServers, serverLabels := map[string]string{}, map[string]string{}
	if c.databases != nil {
		if available := c.databases.Servers(); len(available) > 1 {
			servers = serverOptions(available)
			for code, key := range c.databases.TierServers(ctx) {
				tierServers[code] = key
				serverLabels[code] = c.serverLabel(ctx, key)
			}
		}
	}
	search := strings.TrimSpace(ctx.Request().Query("q"))
	if len(search) > 100 {
		search = search[:100]
	}
	page := tierPage(textFor(ctx), tiers, search, servers, serverLabels, view.can)
	page.Related = relatedTierLinks(ctx, textFor(ctx))
	tierContentsMenu(ctx, textFor(ctx), page.Rows)
	if creating := ctx.Request().Query("new") == "1" && view.can.CreateTier; tier != nil || creating {
		form := props.TierForm{Active: true, Server: domain.MainServer}
		action := tierPath
		if tier != nil {
			form = props.TierForm{Code: tier.Code, Name: tier.Name, Description: tier.Description, Active: tier.Active, Server: domain.MainServer}
			if key := tierServers[tier.Code]; key != "" {
				form.Server = key
			}
			action = tierPath + "/" + url.PathEscape(tier.Code)
		}
		form.Code, form.Name, form.Description = view.Old("code", form.Code), view.Old("name", form.Name), view.Old("description", form.Description)
		form.Server = view.Old("server", form.Server)
		if active, ok := view.old["active"]; ok {
			form.Active = checked(active)
		}
		page.Drawer = &props.TierDrawer{Editing: tier != nil, Action: action, CloseURL: tierPath, Form: form, Servers: servers}
	}
	return corehttp.SuccessResponse(ctx, map[string]any{"data": tiers}, corehttp.ResponseOptions{Component: "tenancy/landlord/Tiers", Props: page, Frame: frame})
}
func (c *LandlordController) StoreTier(ctx contractshttp.Context) contractshttp.Response {
	return c.saveTier(ctx, false)
}
func (c *LandlordController) UpdateTier(ctx contractshttp.Context) contractshttp.Response {
	return c.saveTier(ctx, true)
}
func (c *LandlordController) saveTier(ctx contractshttp.Context, editing bool) contractshttp.Response {
	ability := "tenancy.tiers.create"
	code := ""
	back := tierPath + "?new=1"
	if editing {
		ability = "tenancy.tiers.update"
		code = ctx.Request().Route("code")
		back = tierPath + "?edit=" + url.QueryEscape(code)
	}
	if _, denied := c.actor(ctx, ability); denied != nil {
		return denied
	}
	input, err := requests.ParseLandlordTier(ctx, code)
	if err != nil {
		return landlordFailure(ctx, err, back, nil)
	}
	old := map[string]any{"name": input.Name, "description": input.Description, "active": input.Active, "server": ctx.Request().Input("server")}
	if server := ctx.Request().Input("server"); server != "" && c.databases != nil {
		if _, ok := c.databases.Server(server); !ok {
			return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"server": corehttp.Text(ctx, "tenancy.choose_an_available_database_server", nil)}, Old: old}, back, old)
		}
		input.Server = &server
	}
	if editing {
		err = c.admin.UpdateTier(ctx, input)
	} else {
		err = c.admin.CreateTier(ctx, input)
	}
	if err != nil {
		return landlordFailure(ctx, err, back, old)
	}
	return landlordDone(ctx, tr(ctx, "done_tier_saved"), tierPath)
}
func (c *LandlordController) DeleteTier(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tiers.delete"); denied != nil {
		return denied
	}
	if err := requests.LandlordConfirmation(ctx); err != nil {
		return landlordFailure(ctx, err, tierPath, nil)
	}
	if err := c.admin.DeleteTier(ctx, ctx.Request().Route("code")); err != nil {
		return landlordFailure(ctx, err, tierPath, nil)
	}
	return landlordDone(ctx, tr(ctx, "done_tier_deleted"), tierPath)
}
