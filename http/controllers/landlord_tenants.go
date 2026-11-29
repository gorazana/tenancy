package controllers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	corecontracts "github.com/gorazana/core/contracts"
	"strconv"

	contractshttp "github.com/goravel/framework/contracts/http"
	"net/url"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/requestcontext"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
	"strings"
	"time"
)

const tenantsPath = "/admin/tenants"

var tenantPageSizes = []int{10, 25, 50, 100}

// tenantList builds the tenant directory behind the list and its drawers.
func (c *LandlordController) tenantList(ctx contractshttp.Context, view landlordView) (contracts.TenantPage, props.TenantsPage, error) {
	request := ctx.Request()
	query := contracts.TenantQuery{Search: strings.TrimSpace(request.Query("q")), Status: request.Query("status"), TierCode: request.Query("tier"), Page: corehttp.PageNumber(ctx), PerPage: 25}
	if len(query.Search) > 100 {
		query.Search = query.Search[:100]
	}
	if size, err := strconv.Atoi(request.Query("per_page")); err == nil && slices.Contains(tenantPageSizes, size) {
		query.PerPage = size
	}
	statuses := []string{domain.StatusActive, domain.StatusSuspended, domain.StatusMoving, domain.StatusArchived}
	if !slices.Contains(statuses, query.Status) {
		query.Status = ""
	}
	page, err := c.admin.List(ctx, query)
	if err != nil {
		return page, props.TenantsPage{}, err
	}
	tiers, err := c.admin.Tiers(ctx)
	if err != nil {
		return page, props.TenantsPage{}, err
	}
	tierNames := map[string]string{}
	knownTier := false
	for _, tier := range tiers {
		tierNames[tier.Code] = tier.Name
		knownTier = knownTier || tier.Code == query.TierCode
	}
	if !knownTier {
		query.TierCode = ""
	}
	values := url.Values{}
	for key, value := range map[string]string{"q": query.Search, "status": query.Status, "tier": query.TierCode} {
		if value != "" {
			values.Set(key, value)
		}
	}
	if query.PerPage != 25 {
		values.Set("per_page", strconv.Itoa(query.PerPage))
	}
	filtersOnly := url.Values{}
	for key, entries := range values {
		filtersOnly[key] = entries
	}
	if query.Page > 1 {
		values.Set("page", strconv.Itoa(query.Page))
	}
	at := func(path string) string {
		if len(values) == 0 {
			return path
		}
		return path + "?" + values.Encode()
	}
	without := func(key string) string {
		next := url.Values{}
		for name, entries := range filtersOnly {
			if name != key {
				next[name] = entries
			}
		}
		if len(next) == 0 {
			return tenantsPath
		}
		return tenantsPath + "?" + next.Encode()
	}
	rows := make([]props.TenantRow, 0, len(page.Tenants))
	for _, tenant := range page.Tenants {
		rows = append(rows, tenantRowProps(tenant, tierNames[tenant.TierCode], c.shared, tenantMenu(textFor(ctx), tenant, view.can, at)))
	}
	statusOptions := []props.Option{{Value: "", Label: corehttp.Text(ctx, "tenancy.all_statuses", nil), Selected: query.Status == ""}}
	for _, status := range statuses {
		statusOptions = append(statusOptions, props.Option{Value: status, Label: corehttp.Sentence(status), Selected: status == query.Status})
	}
	tierOptions := []props.Option{{Value: "", Label: corehttp.Text(ctx, "tenancy.all_tiers", nil), Selected: query.TierCode == ""}}
	for _, tier := range tiers {
		tierOptions = append(tierOptions, props.Option{Value: tier.Code, Label: tier.Name, Selected: tier.Code == query.TierCode})
	}
	chips := []props.Link{}
	if query.Status != "" {
		chips = append(chips, props.Link{Label: tr(ctx, "chip_status", map[string]any{"status": tr(ctx, "status_"+query.Status)}), Href: without("status")})
	}
	if query.TierCode != "" {
		chips = append(chips, props.Link{Label: tr(ctx, "chip_tier", map[string]any{"tier": tierNames[query.TierCode]}), Href: without("tier")})
	}
	clear := tenantsPath
	if query.Search != "" {
		clear += "?" + url.Values{"q": {query.Search}}.Encode()
	}
	pagination := corehttp.Pagination(tenantsPath, values, query.Page, query.PerPage, int64(page.Total), tenantPageSizes...)
	noun := "tenants"
	if page.Total == 1 {
		noun = "tenant_2"
	}
	pagination.Noun = tr(ctx, noun)
	return page, props.TenantsPage{
		Rows: rows, Query: query.Search, PerPage: query.PerPage,
		Filtered:  len(filtersOnly) > 0 && (query.Search != "" || len(chips) > 0),
		CanCreate: view.can.Create, CanViewTiers: view.can.ViewTiers,
		ListURL: at(tenantsPath), CreateURL: at(tenantsPath + "/create"),
		FilterMenu: props.FilterMenu{Label: corehttp.Text(ctx, "tenancy.filters", nil), Glyph: "filter", Form: "tenants-query", Count: len(chips), Clear: clear, Groups: []props.FilterGroup{
			{Legend: corehttp.Text(ctx, "tenancy.status", nil), Name: "status", Options: statusOptions}, {Legend: corehttp.Text(ctx, "tenancy.tier", nil), Name: "tier", Options: tierOptions}}},
		FilterChips:    chips,
		Columns:        []props.Column{{Key: "status", Label: corehttp.Text(ctx, "tenancy.status", nil)}, {Key: "licence", Label: corehttp.Text(ctx, "tenancy.licence", nil)}, {Key: "tier", Label: corehttp.Text(ctx, "tenancy.tier", nil)}, {Key: "database", Label: corehttp.Text(ctx, "tenancy.database", nil)}},
		Pagination:     pagination,
		DatabaseAlerts: c.databaseAlerts(ctx, 0),
	}, nil
}

func (c *LandlordController) Tenants(ctx contractshttp.Context) contractshttp.Response {
	frame, view, denied := c.open(ctx, "tenancy.tenants.view", tr(ctx, "tenants"), "tenants")
	if denied != nil {
		return denied
	}
	page, list, err := c.tenantList(ctx, view)
	if err != nil {
		return landlordFailure(ctx, err, "/dashboard", nil)
	}
	return corehttp.SuccessResponse(ctx, map[string]any{"data": page.Tenants, "total": page.Total}, corehttp.ResponseOptions{Component: "tenancy/landlord/Tenants", Props: list, Frame: frame})
}
func (c *LandlordController) ShowTenant(ctx contractshttp.Context) contractshttp.Response {
	frame, view, denied := c.open(ctx, "tenancy.tenants.view", tr(ctx, "tenant_2"), "tenants")
	if denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	details, err := c.admin.Get(ctx, id)
	if err != nil {
		return landlordFailure(ctx, err, tenantsPath, nil)
	}
	tenant := details.Tenant
	frame.AddCrumb(tenant.Name, "")
	frame.Title = tenantPageTitle(ctx, tenant.Name)
	path := landlordPath(id)
	in := recordInput{
		Details: details, Path: path, Shared: c.shared, DatabaseAlerts: c.databaseAlerts(ctx, id),
		Can: props.TenantAbilities{Update: view.can.Update, Archive: view.can.Archive, AddDomain: view.can.AddDomain, RemoveDomain: view.can.RemoveDomain,
			ProvisionOwner: c.ownerProvisioner != nil && view.can.Update, Migrate: view.can.Migrate, Transfer: view.can.Transfer},
		OldHost: view.Old("host", ""), OwnerName: view.Old("owner_name", ""), OwnerEmail: view.Old("owner_email", ""),
		OwnerReady:    tenant.CheckAccessAt(time.Now()) == nil,
		StatusOptions: landlordOptions([]string{"active", "suspended"}, tenant.Status, false),
	}
	if tenant.PlatformSite() {
		// The platform-site tenant stays in service (CMS-PLAT-01).
		in.Can.Archive = false
		in.Can.AddDomain = false
		in.Can.ProvisionOwner = false
		in.StatusOptions = landlordOptions([]string{"active"}, tenant.Status, false)
	}
	if host, ok := domain.CanonicalHost(details.Domains); ok {
		in.SiteURL = "https://" + host
	}
	busy := details.Restoring || tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != ""
	// The database tab shows the storage kind in use and the current database's
	// ID; one dropdown offers the shared store (when isolated), a new isolated
	// database, or a free one to reuse.
	target := tenant.PendingConnection
	if tenant.CleanupConnection != "" {
		target = tenant.Connection
	}
	database := props.TenantDatabase{TransferTarget: target, CanIsolate: c.databases != nil,
		CanRunTransfer: !details.Restoring && (tenant.Status == domain.StatusActive || tenant.PendingConnection != "" || tenant.CleanupConnection != "")}
	isolated := tenant.Connection != c.shared
	if isolated {
		database.ID = tenant.Connection
		if c.databases != nil {
			if record, ok := c.databases.ByConnection(ctx, tenant.Connection); ok {
				database.ID, database.Created = record.ID, record.CreatedAt.Format("2006-01-02")
				database.Server = c.serverLabel(ctx, record.Server)
			}
		}
	}
	if c.databases != nil {
		database.Servers = serverOptions(c.databases.Servers())
		server := c.databases.DefaultServer(ctx, tenant.TierCode)
		database.DefaultServer = props.ServerOption{Key: server.Key, Label: server.Label}
	}
	if c.migrate != nil {
		database.SchemaPending, database.SchemaKnown = c.migrate.Pending(ctx, id)
	}
	fallback := usecases.DestinationNew
	if isolated {
		fallback = usecases.DestinationShared
	}
	database.Destination = view.Old("destination", fallback)
	if target != "" {
		database.TransferTargetLabel = c.databaseLabel(ctx, target)
	}
	in.Database = database
	now := time.Now()
	licenceValid := (tenant.LicenseStatus == "" || tenant.LicenseStatus == domain.LicenseActive || tenant.LicenseStatus == domain.LicenseTrial) &&
		(tenant.LicenseStartsAt == nil || !now.Before(*tenant.LicenseStartsAt)) && (tenant.LicenseEndsAt == nil || now.Before(*tenant.LicenseEndsAt))
	tierReady := tenant.TierCode == "" || (details.Tier != nil && details.Tier.Active)
	in.Checks = []props.SetupCheck{
		{Label: corehttp.Text(ctx, "tenancy.tenant_is_active", nil), Done: tenant.Status == domain.StatusActive, Hint: corehttp.Text(ctx, "tenancy.set_the_status_to_active_when", nil), Href: tabPath(id, "overview")},
		{Label: corehttp.Text(ctx, "tenancy.licence_is_valid_today", nil), Done: licenceValid, Hint: corehttp.Text(ctx, "tenancy.use_an_active_or_trial_licence", nil), Href: path + "/edit"},
		{Label: corehttp.Text(ctx, "tenancy.tier_is_available", nil), Done: tierReady, Hint: corehttp.Text(ctx, "tenancy.choose_an_active_tier_or_none", nil), Href: path + "/edit"},
	}
	if !tenant.PlatformSite() {
		// The platform-site tenant serves the landlord hosts: it needs no domain.
		in.Checks = append(in.Checks, props.SetupCheck{Label: corehttp.Text(ctx, "tenancy.domain_assigned", nil), Done: len(details.Domains) > 0, Hint: corehttp.Text(ctx, "tenancy.add_the_tenants_web_address_so", nil), Href: tabPath(id, "domains")})
	}
	tab := ctx.Request().Query("tab")
	for _, candidate := range tenantTabs {
		if (candidate.key == "database" && !view.can.Migrate && !view.can.Transfer) ||
			(candidate.key == "lifecycle" && (busy || tenant.PlatformSite() || (!view.can.Archive && !view.can.Update))) {
			continue
		}
		in.Tabs = append(in.Tabs, props.RecordTab{Key: candidate.key, Label: tr(ctx, candidate.label), Glyph: candidate.glyph, Href: tabPath(id, candidate.key)})
	}
	if !slices.ContainsFunc(in.Tabs, func(t props.RecordTab) bool { return t.Key == tab }) {
		tab = "overview"
	}
	for i := range in.Tabs {
		in.Tabs[i].Current = in.Tabs[i].Key == tab
	}
	in.Tab = tab
	in.OwnerInvitationReady = tab == "people" && in.OwnerReady && !tenant.PlatformSite() && view.can.Update && ownerInvitationReady(ctx, c.ownerProvisioner)
	if tab == "people" && c.ownerProvisioner != nil && in.OwnerReady {
		owner, found, err := c.ownerProvisioner.Owner(ctx, id)
		if err != nil {
			corehttp.Log(ctx).Warningf("Tenant owner %d is unavailable: %v", id, err)
			in.OwnerUnavailable = true
		} else if found {
			in.Owner = &props.TenantOwner{Name: owner.Name, Email: owner.Email, Status: owner.Status, PasswordChangeRequired: owner.PasswordChangeRequired}
		}
		in.OwnerPassword = pullOwnerPassword(ctx, id)
	}
	profile, err := c.admin.Profile(ctx, id)
	if err != nil {
		corehttp.Log(ctx).Warningf("Tenant profile %d is unavailable: %v", id, err)
	}
	in.Profile = profile
	in.ProfileForm = profileProps(profile)
	form := &in.ProfileForm
	for key, field := range map[string]*string{"address": &form.Address, "city": &form.City, "region": &form.Region, "postal_code": &form.PostalCode, "country": &form.Country, "phone": &form.Phone, "email": &form.Email, "website": &form.Website, "contact": &form.Contact, "motto": &form.Motto} {
		*field = view.Old(key, *field)
	}
	if profile.HasLogo() {
		version := int64(0)
		if profile.UpdatedAt != nil {
			version = profile.UpdatedAt.Unix()
		}
		in.LogoURL = path + "/logo?v=" + strconv.FormatInt(version, 10)
	}
	return corehttp.SuccessResponse(ctx, map[string]any{"data": details}, corehttp.ResponseOptions{Component: "tenancy/landlord/Tenant", Props: recordPage(in), Frame: frame})
}

// CreateTenant opens the new-tenant drawer over the directory.
func (c *LandlordController) CreateTenant(ctx contractshttp.Context) contractshttp.Response {
	frame, view, denied := c.open(ctx, "tenancy.tenants.create", tr(ctx, "add_a_tenant"), "tenants")
	if denied != nil {
		return denied
	}
	_, list, err := c.tenantList(ctx, view)
	if err != nil {
		return landlordFailure(ctx, err, "/dashboard", nil)
	}
	return c.tenantForm(ctx, frame, view, list, nil)
}

// EditTenant opens the edit drawer over the directory.
func (c *LandlordController) EditTenant(ctx contractshttp.Context) contractshttp.Response {
	frame, view, denied := c.open(ctx, "tenancy.tenants.update", tr(ctx, "edit_tenant"), "tenants")
	if denied != nil {
		return denied
	}
	_, list, err := c.tenantList(ctx, view)
	if err != nil {
		return landlordFailure(ctx, err, "/dashboard", nil)
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	details, err := c.admin.Get(ctx, id)
	if err != nil {
		return landlordFailure(ctx, err, tenantsPath, nil)
	}
	return c.tenantForm(ctx, frame, view, list, &details.Tenant)
}
func (c *LandlordController) tenantForm(ctx contractshttp.Context, frame *corehttp.Frame, view landlordView, list props.TenantsPage, tenant *domain.Tenant) contractshttp.Response {
	tiers, err := c.admin.Tiers(ctx)
	if err != nil {
		return landlordFailure(ctx, err, tenantsPath, nil)
	}
	drawer := &props.TenantDrawer{Creating: tenant == nil, Action: tenantsPath, CloseURL: list.ListURL, Form: props.TenantForm{LicenseStatus: "active"}}
	form := &drawer.Form
	if tenant == nil {
		frame.AddCrumb(corehttp.Text(ctx, "tenancy.add_a_tenant", nil), "")
	} else {
		form.Name, form.Slug, form.TierCode = tenant.Name, tenant.Slug, tenant.TierCode
		if tenant.LicenseStatus != "" {
			form.LicenseStatus = tenant.LicenseStatus
		}
		if tenant.LicenseStartsAt != nil {
			form.LicenseStartsAt = tenant.LicenseStartsAt.Format("2006-01-02")
		}
		if tenant.LicenseEndsAt != nil {
			form.LicenseEndsAt = tenant.LicenseEndsAt.Format("2006-01-02")
		}
		drawer.Action = landlordPath(tenant.ID)
		frame.Title = tr(ctx, "edit_named", map[string]any{"name": tenant.Name}) + " · " + tr(ctx, "tenants")
		frame.AddCrumb(tenant.Name, landlordPath(tenant.ID))
		frame.AddCrumb(corehttp.Text(ctx, "tenancy.edit", nil), "")
	}
	for key, field := range map[string]*string{"name": &form.Name, "slug": &form.Slug, "tier_code": &form.TierCode, "license_status": &form.LicenseStatus, "license_starts_at": &form.LicenseStartsAt, "license_ends_at": &form.LicenseEndsAt} {
		*field = view.Old(key, *field)
	}
	drawer.TierOptions = []props.Option{{Value: "", Label: corehttp.Text(ctx, "tenancy.no_tier", nil), Selected: form.TierCode == ""}}
	for _, tier := range tiers {
		if tier.Active || tier.Code == form.TierCode {
			label := tier.Name
			if !tier.Active {
				label += " (inactive)"
			}
			drawer.TierOptions = append(drawer.TierOptions, props.Option{Value: tier.Code, Label: label, Selected: tier.Code == form.TierCode})
		}
	}
	drawer.LicenseOptions = landlordOptions([]string{"active", "trial", "suspended", "expired"}, form.LicenseStatus, false)
	if tenant == nil {
		form.Storage = view.Old("storage", "shared")
		drawer.CanIsolate = c.databases != nil
		if c.databases != nil {
			drawer.Servers = serverOptions(c.databases.Servers())
			form.Server = view.Old("server", "")
		}
	}
	list.Drawer = drawer
	return corehttp.SuccessResponse(ctx, map[string]any{}, corehttp.ResponseOptions{Component: "tenancy/landlord/Tenants", Props: list, Frame: frame})
}
func (c *LandlordController) StoreTenant(ctx contractshttp.Context) contractshttp.Response {
	actor, denied := c.actor(ctx, "tenancy.tenants.create")
	if denied != nil {
		return denied
	}
	input, err := requests.ParseLandlordTenant(ctx)
	if err != nil {
		return landlordFailure(ctx, err, "/admin/tenants/create", nil)
	}
	input.OwnerID = actor
	storage := strings.TrimSpace(ctx.Request().Input("storage"))
	if storage == "" {
		storage = "shared"
	}
	old := tenantOld(input)
	old["storage"] = storage
	server := strings.TrimSpace(ctx.Request().Input("server"))
	old["server"] = server
	choice := usecases.DestinationNew
	if server != "" {
		choice = usecases.DestinationOn(server)
	}
	if storage != "shared" && (storage != "isolated" || c.databases == nil) {
		return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"storage": corehttp.Text(ctx, "tenancy.choose_shared_or_isolated_storage", nil)}, Old: old}, "/admin/tenants/create", old)
	}
	tenant, err := c.admin.Create(ctx, input)
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) && tenant != nil {
		// The tenant exists; its owner's provisioning installs them again.
		return permissionsWarning(ctx, err, landlordPath(tenant.ID))
	}
	if err != nil {
		return landlordFailure(ctx, err, "/admin/tenants/create", old)
	}
	if storage == "shared" {
		return landlordDone(ctx, tr(ctx, "done_created_shared"), landlordPath(tenant.ID))
	}
	// The tenant starts empty on the shared store; a new isolated database is
	// created for it, named by a random ID, and the tenant is moved into it.
	// Detach first: a timeout derived from the pooled request wrapper would
	// watch it from another goroutine (RACE-01).
	bounded, cancel := context.WithTimeout(requestcontext.Detach(ctx), 10*time.Minute)
	defer cancel()
	target, err := c.databases.Move(bounded, tenant.ID, choice)
	if err != nil {
		corehttp.Log(ctx).Warningf("New tenant %d stayed on shared storage: %v", tenant.ID, err)
		corehttp.FlashNotice(ctx, corehttp.ToneWarning, corehttp.Text(ctx, "tenancy.the_tenant_was_created_on_the", nil))
		return corehttp.SuccessResponse(ctx, map[string]any{"message": corehttp.Text(ctx, "tenancy.created_on_shared_storage", nil), "data": tenant}, corehttp.ResponseOptions{Redirect: tabPath(tenant.ID, "database")})
	}
	return landlordDone(ctx, tr(ctx, "done_created_isolated", map[string]any{"database": c.databaseLabel(ctx, target)}), landlordPath(tenant.ID))
}

// databaseAlerts lists isolated-database problems as callout items: every
// problem on the Tenants list (tenant 0), or one tenant's own on its page.
func (c *LandlordController) databaseAlerts(ctx context.Context, tenant uint) *props.Alert {
	if c.databases == nil {
		return nil
	}
	problems, err := c.databases.Health(ctx, false)
	if err != nil || len(problems) == 0 {
		return nil
	}
	var items []props.AlertItem
	danger := 0
	for _, problem := range problems {
		if tenant != 0 && problem.Tenant != tenant {
			continue
		}
		label := tr(ctx, "unused_database", map[string]any{"id": problem.Database.ShortID()})
		href := ""
		if problem.Tenant != 0 {
			label = tr(ctx, "tenant_number", map[string]any{"id": problem.Tenant})
			if details, err := c.admin.Get(ctx, problem.Tenant); err == nil {
				label = details.Tenant.Name
			}
			href = tabPath(problem.Tenant, "database")
		}
		if problem.Severity == "danger" {
			danger++
		}
		items = append(items, props.AlertItem{Label: label, Detail: problem.Message, Href: href})
	}
	if len(items) == 0 {
		return nil
	}
	if danger == 0 {
		return &props.Alert{Tone: "warning", Title: corehttp.Text(ctx, "tenancy.unused_isolated_databases", nil), Message: corehttp.Text(ctx, "tenancy.these_databases_are_not_used_by", nil), Items: items}
	}
	title := tr(ctx, "tenants_cannot_open_count", map[string]any{"count": danger})
	if tenant != 0 {
		title = tr(ctx, "this_tenant_cannot_open")
	}
	return &props.Alert{Tone: "danger", Role: "alert", Title: title,
		Message: corehttp.Text(ctx, "tenancy.a_database_server_was_removed_repointed", nil), Items: items}
}

// serverLabel names a placement server for people.
func (c *LandlordController) serverLabel(ctx context.Context, key string) string {
	if c.databases != nil {
		if server, ok := c.databases.Server(key); ok {
			return server.Label
		}
	}
	if key == "" || key == domain.MainServer {
		return tr(ctx, "main_server")
	}
	return key
}

// databaseLabel names a connection for people: its database ID when recorded.
func (c *LandlordController) databaseLabel(ctx context.Context, connection string) string {
	if c.databases != nil {
		if database, ok := c.databases.ByConnection(ctx, connection); ok {
			if len(c.databases.Servers()) > 1 {
				return tr(ctx, "database_on_server", map[string]any{"id": database.ShortID(), "server": c.serverLabel(ctx, database.Server)})
			}
			return tr(ctx, "database_id_short", map[string]any{"id": database.ShortID()})
		}
	}
	return connection
}
func (c *LandlordController) UpdateTenant(ctx contractshttp.Context) contractshttp.Response {
	_, denied := c.actor(ctx, "tenancy.tenants.update")
	if denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	input, err := requests.ParseLandlordTenant(ctx)
	if err != nil {
		return landlordFailure(ctx, err, landlordPath(id)+"/edit", nil)
	}
	if err = c.admin.Update(ctx, id, input); err != nil {
		return landlordFailure(ctx, err, landlordPath(id)+"/edit", tenantOld(input))
	}
	return landlordDone(ctx, tr(ctx, "done_saved"), landlordPath(id))
}
func tenantOld(in contracts.TenantInput) map[string]any {
	old := map[string]any{"name": in.Name, "slug": in.Slug, "tier_code": in.TierCode, "license_status": in.LicenseStatus, "license_starts_at": "", "license_ends_at": ""}
	if in.LicenseStartsAt != nil {
		old["license_starts_at"] = in.LicenseStartsAt.Format("2006-01-02")
	}
	if in.LicenseEndsAt != nil {
		old["license_ends_at"] = in.LicenseEndsAt.Format("2006-01-02")
	}
	return old
}
func (c *LandlordController) mutation(ctx contractshttp.Context, ability, tab, message string, fn func(uint) error) contractshttp.Response {
	if _, denied := c.actor(ctx, ability); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	if err = fn(id); err != nil {
		return landlordFailure(ctx, err, tabPath(id, tab), nil)
	}
	return landlordDone(ctx, message, tabPath(id, tab))
}

// tenantTabs are the record page's sections; each opens on its own.
var tenantTabs = []struct{ key, label, glyph string }{
	{"overview", "overview", "tenant"}, {"profile", "profile", "profile"}, {"domains", "domains", "globe"},
	{"people", "people", "people"}, {"database", "database", "database"}, {"lifecycle", "lifecycle", "archive"},
}

// tabPath links to one section of a tenant's record page.
func tabPath(id uint, tab string) string {
	if tab == "" || tab == "overview" {
		return landlordPath(id)
	}
	return landlordPath(id) + "?tab=" + tab
}
func (c *LandlordController) ArchiveTenant(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.tenants.delete", "lifecycle", tr(ctx, "done_archived"), func(id uint) error {
		if err := requests.LandlordConfirmation(ctx, "archive_confirm"); err != nil {
			return err
		}
		return c.admin.Archive(ctx, id)
	})
}
func (c *LandlordController) RestoreTenant(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.tenants.update", "lifecycle", tr(ctx, "done_restored"), func(id uint) error { return c.admin.Restore(ctx, id) })
}
func (c *LandlordController) TenantStatus(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.tenants.update", "overview", tr(ctx, "done_status"), func(id uint) error { return c.manage.SetStatus(ctx, id, ctx.Request().Input("status")) })
}
func (c *LandlordController) AddTenantDomain(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.domains.create", "domains", tr(ctx, "done_domain_added"), func(id uint) error {
		host, err := domain.NormalizeHost(ctx.Request().Input("host"))
		if err != nil || c.landlordHosts[host] {
			return &requests.LandlordValidationError{Fields: map[string]string{"host": corehttp.Text(ctx, "tenancy.enter_an_exact_tenant_domain_that", nil)}, Old: map[string]any{"host": ctx.Request().Input("host")}}
		}
		return c.manage.AddDomain(ctx, id, host)
	})
}

// MakePrimaryTenantDomain switches the canonical host; choosing among the
// tenant's assigned domains is part of assigning them.
func (c *LandlordController) MakePrimaryTenantDomain(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.domains.create", "domains", tr(ctx, "done_domain_primary"), func(id uint) error { return c.manage.MakePrimaryDomain(ctx, id, ctx.Request().Input("host")) })
}
func (c *LandlordController) RemoveTenantDomain(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.domains.delete", "domains", tr(ctx, "done_domain_removed"), func(id uint) error { return c.admin.RemoveDomain(ctx, id, ctx.Request().Input("host")) })
}
func (c *LandlordController) MigrateTenant(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.databases.migrate", "database", tr(ctx, "done_migrated"), func(id uint) error { return c.migrate.Execute(ctx, id) })
}
func (c *LandlordController) TransferTenant(ctx contractshttp.Context) contractshttp.Response {
	userID, denied := c.actor(ctx, "tenancy.databases.transfer")
	if denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "database")
	old := map[string]any{"destination": ctx.Request().Input("destination")}
	if err := requests.LandlordConfirmation(ctx, "transfer_confirm"); err != nil {
		return landlordFailure(ctx, err, back, old)
	}
	// Detach first: a timeout derived from the pooled request wrapper would
	// watch it from another goroutine (RACE-01).
	bounded, cancel := context.WithTimeout(requestcontext.Detach(ctx), 10*time.Minute)
	defer cancel()
	// The dropdown offers destinations; a recorded move is resumed (and
	// the API transfers) by connection name.
	if c.databases == nil {
		return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"destination": corehttp.Text(ctx, "tenancy.moving_tenants_is_not_available", nil)}, Old: old}, back, old)
	}
	if c.jobs != nil {
		return c.queueTransfer(ctx, userID, id, back, old)
	}
	var target string
	if choice := strings.TrimSpace(ctx.Request().Input("destination")); choice != "" {
		// "shared", "new" (tier default server) or "new:<server>"; Move rejects others.
		target, err = c.databases.Move(bounded, id, choice)
	} else {
		target = strings.TrimSpace(ctx.Request().Input("connection"))
		err = c.databases.Resume(bounded, id, target)
	}
	if errors.Is(err, usecases.ErrUnknownDestination) {
		return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"destination": corehttp.Text(ctx, "tenancy.choose_where_to_move_the_tenant", nil)}, Old: old}, back, old)
	}
	if err != nil {
		return landlordFailure(ctx, err, back, old)
	}
	if target == c.shared {
		return landlordDone(ctx, tr(ctx, "done_moved_shared"), back)
	}
	return landlordDone(ctx, tr(ctx, "done_moved_isolated", map[string]any{"database": c.databaseLabel(ctx, target)}), back)
}

// queueTransfer starts the move as a background job (PERF-003): it is not
// bound by the request deadline and survives a restart. The job rechecks
// the operator's permission before it runs.
func (c *LandlordController) queueTransfer(ctx contractshttp.Context, userID, id uint, back string, old map[string]any) contractshttp.Response {
	from, _, err := c.databases.Placement(ctx, id)
	if err != nil {
		return landlordFailure(ctx, err, back, old)
	}
	payload := usecases.TransferPayload{Tenant: id, From: from}
	if choice := strings.TrimSpace(ctx.Request().Input("destination")); choice != "" {
		if !c.databases.ValidDestination(choice) {
			return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"destination": corehttp.Text(ctx, "tenancy.choose_where_to_move_the_tenant", nil)}, Old: old}, back, old)
		}
		payload.Destination = choice
	} else {
		payload.Connection = strings.TrimSpace(ctx.Request().Input("connection"))
	}
	key := fmt.Sprintf("tenant:%d:from:%s:to:%s%s", id, from, payload.Destination, payload.Connection)
	if _, err := c.jobs.Dispatch(ctx, corecontracts.JobRequest{Type: usecases.TransferJob, Payload: payload, IdempotencyKey: key, RequestedBy: userID}); err != nil {
		return landlordFailure(ctx, err, back, old)
	}
	return landlordDone(ctx, tr(ctx, "done_move_queued"), back)
}

// ProvisionTenantOwner creates the tenant's first owner with a generated
// temporary password, shown once on the people tab (PWD-01).
func (c *LandlordController) ProvisionTenantOwner(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	input, err := requests.ParseTenantOwner(ctx)
	if err != nil {
		return landlordFailure(ctx, err, tabPath(id, "people"), nil)
	}
	if c.ownerProvisioner == nil {
		return landlordFailure(ctx, domain.ErrBusy, tabPath(id, "people"), nil)
	}
	_, temporary, err := c.ownerProvisioner.Execute(ctx, id, input)
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		revealOwnerPassword(ctx, id, temporary)
		return permissionsWarning(ctx, err, tabPath(id, "people"))
	}
	if err != nil {
		return landlordFailure(ctx, err, tabPath(id, "people"), map[string]any{"owner_name": input.Name, "owner_email": input.Email})
	}
	corehttp.Audit(ctx, corecontracts.AuditEvent{Type: "tenancy.owner.provisioned", Module: "tenancy", Action: "owner.provisioned", Outcome: corecontracts.AuditSuccess,
		SubjectKind: "tenant", SubjectID: strconv.FormatUint(uint64(id), 10), Changes: []corecontracts.AuditChange{{Field: "owner_email", After: input.Email}}})
	return ownerPasswordDone(ctx, id, tr(ctx, "done_owner"), temporary)
}

// ResetTenantOwnerPassword gives the tenant's owner a new generated temporary
// password, shown once (the operator's lost-password path). The owner is
// signed out everywhere and must choose a new password at next sign-in. It
// needs the ability that provisions the owner.
func (c *LandlordController) ResetTenantOwnerPassword(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	if c.ownerProvisioner == nil {
		return landlordFailure(ctx, domain.ErrBusy, tabPath(id, "people"), nil)
	}
	temporary, err := c.ownerProvisioner.ResetPassword(ctx, id)
	if err != nil {
		return landlordFailure(ctx, err, tabPath(id, "people"), nil)
	}
	// The value is never recorded: only that the operator reset it.
	corehttp.Audit(ctx, corecontracts.AuditEvent{Type: "tenancy.owner.password_reset", Module: "tenancy", Action: "owner.password_reset", Outcome: corecontracts.AuditSuccess,
		SubjectKind: "tenant", SubjectID: strconv.FormatUint(uint64(id), 10), Changes: []corecontracts.AuditChange{{Field: "owner_password", After: "reset"}}})
	return ownerPasswordDone(ctx, id, tr(ctx, "done_owner_password_reset"), temporary)
}

// UpdateProfile saves the tenant's optional profile details.
func (c *LandlordController) UpdateProfile(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	request := ctx.Request()
	in := domain.Profile{Address: request.Input("address"), City: request.Input("city"), Region: request.Input("region"), PostalCode: request.Input("postal_code"), Country: request.Input("country"), Phone: request.Input("phone"), Email: request.Input("email"), Website: request.Input("website"), Contact: request.Input("contact"), Motto: request.Input("motto")}
	saved, err := c.admin.SaveProfile(ctx, id, in)
	if err != nil {
		var invalid *usecases.ProfileError
		if errors.As(err, &invalid) {
			old := map[string]any{"address": saved.Address, "city": saved.City, "region": saved.Region, "postal_code": saved.PostalCode, "country": saved.Country, "phone": saved.Phone, "email": saved.Email, "website": saved.Website, "contact": saved.Contact, "motto": saved.Motto}
			return landlordFailure(ctx, &requests.LandlordValidationError{Fields: invalid.Fields, Old: old}, tabPath(id, "profile"), old)
		}
		return landlordFailure(ctx, err, tabPath(id, "profile"), nil)
	}
	return landlordDone(ctx, tr(ctx, "done_profile"), tabPath(id, "profile"))
}

// UploadLogo replaces the tenant's logo with an uploaded PNG or JPEG image.
func (c *LandlordController) UploadLogo(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "profile")
	file, err := ctx.Request().File("logo")
	if err != nil {
		return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"logo": corehttp.Text(ctx, "tenancy.choose_an_image_to_upload", nil)}}, back, nil)
	}
	if size, err := file.Size(); err != nil || size > domain.MaxLogoBytes {
		return landlordFailure(ctx, &requests.LandlordValidationError{Fields: map[string]string{"logo": corehttp.Text(ctx, "tenancy.choose_an_image_of_up_to", nil)}}, back, nil)
	}
	data, err := os.ReadFile(file.File())
	if err != nil {
		return landlordFailure(ctx, err, back, nil)
	}
	if err := c.admin.SetLogo(ctx, id, data); err != nil {
		var invalid *usecases.ProfileError
		if errors.As(err, &invalid) {
			return landlordFailure(ctx, &requests.LandlordValidationError{Fields: invalid.Fields}, back, nil)
		}
		return landlordFailure(ctx, err, back, nil)
	}
	return landlordDone(ctx, tr(ctx, "done_logo"), back)
}

// RemoveLogo deletes the tenant's logo.
func (c *LandlordController) RemoveLogo(ctx contractshttp.Context) contractshttp.Response {
	return c.mutation(ctx, "tenancy.tenants.update", "profile", tr(ctx, "done_logo_removed"), func(id uint) error { return c.admin.RemoveLogo(ctx, id) })
}

// Logo serves the tenant's logo to operators who can view the tenant.
func (c *LandlordController) Logo(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.view"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	data, mime, err := c.admin.Logo(ctx, id)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	ctx.Response().Header("Cache-Control", "private, max-age=86400")
	ctx.Response().Header("X-Content-Type-Options", "nosniff")
	// An image never runs script or loads anything, even if opened directly.
	ctx.Response().Header("Content-Security-Policy", "default-src 'none'; sandbox")
	ctx.Response().Header("Content-Disposition", "inline")
	return ctx.Response().Data(contractshttp.StatusOK, mime, data)
}

// addressLines formats a profile's postal address for display, skipping blank parts.
func addressLines(profile domain.Profile) []string {
	lines := []string{}
	for _, line := range strings.Split(profile.Address, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	join := func(parts ...string) string {
		kept := slices.DeleteFunc(parts, func(part string) bool { return part == "" })
		return strings.Join(kept, ", ")
	}
	if locality := join(profile.City, strings.TrimSpace(profile.Region+" "+profile.PostalCode)); locality != "" {
		lines = append(lines, locality)
	}
	if profile.Country != "" {
		lines = append(lines, profile.Country)
	}
	return lines
}

// ownerPasswordFlash keeps a generated owner password for the next render of
// the same tenant's page only.
const ownerPasswordFlash = "tenancy_owner_password"

// revealOwnerPassword stores the generated password for one render of this
// tenant's page. It is never put in old input, errors, notices or logs.
func revealOwnerPassword(ctx contractshttp.Context, id uint, temporary string) {
	if temporary != "" && !corehttp.WantsJSON(ctx) {
		corehttp.FlashSecret(ctx, ownerPasswordFlash, strconv.FormatUint(uint64(id), 10)+":"+temporary)
	}
}

// ownerPasswordDone confirms an owner change. Browsers see the temporary
// password once on the people tab; JSON clients receive it in this response.
func ownerPasswordDone(ctx contractshttp.Context, id uint, message, temporary string) contractshttp.Response {
	revealOwnerPassword(ctx, id, temporary)
	corehttp.FlashStatus(ctx, message)
	body := map[string]any{"message": message}
	if temporary != "" && corehttp.WantsJSON(ctx) {
		body["temporary_password"] = temporary
	}
	return corehttp.SuccessResponse(ctx, body, corehttp.ResponseOptions{Redirect: tabPath(id, "people")})
}

// pullOwnerPassword consumes the one-time password if it belongs to tenant id.
func pullOwnerPassword(ctx contractshttp.Context, id uint) string {
	if corehttp.WantsJSON(ctx) {
		return ""
	}
	tenant, password, found := strings.Cut(corehttp.PullSecret(ctx, ownerPasswordFlash), ":")
	if !found || tenant != strconv.FormatUint(uint64(id), 10) {
		return ""
	}
	return password
}
