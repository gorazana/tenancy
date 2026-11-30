package controllers

import (
	"context"
	"errors"
	"fmt"
	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
	"strconv"
)

const landlordNamespace = "landlord_tenancy"

// OwnerProvisioner creates, describes and resets a tenant's owner through
// the identity provider (core/contracts.TenantAccounts) under the tenant's operation lock.
type OwnerProvisioner interface {
	Execute(context.Context, uint, corecontracts.TenantOwnerInput) (uint, string, error)
	ResetPassword(context.Context, uint) (string, error)
	Owner(context.Context, uint) (corecontracts.TenantOwnerSummary, bool, error)
}

type LandlordController struct {
	ownerProvisioner OwnerProvisioner
	admin            *usecases.Administration
	manage           *usecases.Manage
	transfer         *usecases.Transfer
	migrate          *usecases.Migrate
	connections      []string
	databases        *usecases.Databases
	jobs             corecontracts.JobDispatcher
	shared           string
	landlordHosts    map[string]bool
}

func NewLandlordController(admin *usecases.Administration, manage *usecases.Manage, transfer *usecases.Transfer, migrate *usecases.Migrate, connections []string, shared string, landlordHosts map[string]bool) *LandlordController {
	return &LandlordController{admin: admin, manage: manage, transfer: transfer, migrate: migrate, connections: append([]string(nil), connections...), shared: shared, landlordHosts: landlordHosts}
}
func (c *LandlordController) actor(ctx contractshttp.Context, ability string) (uint, contractshttp.Response) {
	host, err := domain.NormalizeHost(ctx.Request().Origin().Host)
	if err != nil || (len(c.landlordHosts) > 0 && !c.landlordHosts[host]) {
		return 0, corehttp.NotFoundResponse(ctx)
	}
	id, err := corehttp.LandlordUserID(ctx)
	if err != nil {
		return 0, corehttp.UnauthorizedResponse(ctx, corehttp.ResponseOptions{Redirect: "/login", Namespace: "auth"})
	}
	if !facades.Gate(ctx).Allows(ability, nil) {
		return 0, corehttp.ForbiddenResponse(ctx)
	}
	return id, nil
}

// WorkspaceKey is the Tenants workspace's launcher key.
const WorkspaceKey = "tenancy"

// landlordView is what every landlord page knows before its own data: the
// operator's abilities and the input flashed back after a failed form.
type landlordView struct {
	can landlordAbilities
	old map[string]any
}

// landlordAbilities are the operator's Gate answers for the Tenants workspace.
type landlordAbilities struct {
	Create, Update, Archive, AddDomain, RemoveDomain, Migrate, Transfer bool
	ViewTiers, CreateTier, UpdateTier, DeleteTier                       bool
}

// Old returns the flashed value for a field, or fallback.
func (v landlordView) Old(key, fallback string) string {
	if value, ok := v.old[key]; ok {
		return fmt.Sprint(value)
	}
	return fallback
}

// open builds a page in the Tenants workspace after the landlord-host, identity
// and Gate checks. section selects the sidebar entry: tenants or tiers.
func (c *LandlordController) open(ctx contractshttp.Context, ability, title, section string) (*corehttp.Frame, landlordView, contractshttp.Response) {
	if _, denied := c.actor(ctx, ability); denied != nil {
		return nil, landlordView{}, denied
	}
	frame, err := corehttp.WorkspacePage(ctx, corehttp.WorkspacePageOptions{
		Title:       tenantPageTitle(ctx, title),
		Active:      WorkspaceKey,
		Section:     section,
		RecordVisit: ctx.Request().Method() == "GET",
	})
	if err != nil {
		return nil, landlordView{}, corehttp.WorkspaceFailure(ctx, err)
	}
	form := corehttp.PullForm(ctx, landlordNamespace)
	frame.Form = &form
	gate := facades.Gate(ctx)
	allows := func(ability string) bool { return gate.Allows(ability, nil) }
	return frame, landlordView{old: form.Old, can: landlordAbilities{
		Create: allows("tenancy.tenants.create"), Update: allows("tenancy.tenants.update"), Archive: allows("tenancy.tenants.delete"),
		AddDomain: allows("tenancy.domains.create"), RemoveDomain: allows("tenancy.domains.delete"),
		Migrate: allows("tenancy.databases.migrate"), Transfer: allows("tenancy.databases.transfer"),
		ViewTiers: allows("tenancy.tiers.view"), CreateTier: allows("tenancy.tiers.create"),
		UpdateTier: allows("tenancy.tiers.update"), DeleteTier: allows("tenancy.tiers.delete"),
	}}, nil
}
func landlordPath(id uint) string { return "/admin/tenants/" + strconv.FormatUint(uint64(id), 10) }
func landlordFailure(ctx contractshttp.Context, err error, back string, old map[string]any) contractshttp.Response {
	o := corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace, Old: old}
	var validation *requests.LandlordValidationError
	switch {
	case errors.As(err, &validation):
		o.Errors = validation.Fields
		if validation.Old != nil {
			o.Old = validation.Old
		}
		return corehttp.ValidationResponse(ctx, o)
	case errors.Is(err, corecontracts.ErrTenantOwnerExists):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.this_tenant_already_has_a_tenant", nil), o)
	case errors.Is(err, corecontracts.ErrTenantOwnerMissing):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.this_tenant_has_no_owner_yet", nil), o)
	case errors.Is(err, corecontracts.ErrInvalidTenantOwner):
		return corehttp.FailedResponse(ctx, 422, corehttp.Text(ctx, "tenancy.review_the_tenant_owner_name_email", nil), o)
	case errors.Is(err, domain.ErrInvalid):
		return corehttp.FailedResponse(ctx, 422, corehttp.Text(ctx, "tenancy.review_the_submitted_values_and_choose", nil), o)
	case errors.Is(err, domain.ErrNotFound):
		return corehttp.NotFoundResponse(ctx, o)
	case errors.Is(err, domain.ErrForbidden):
		return corehttp.ForbiddenResponse(ctx, o)
	case errors.Is(err, domain.ErrRestoreInProgress):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.restore_in_progress", nil), o)
	case errors.Is(err, domain.ErrBusy), errors.Is(err, domain.ErrLockCapacity), errors.Is(err, context.DeadlineExceeded):
		return corehttp.FailedResponse(ctx, 503, corehttp.Text(ctx, "tenancy.a_database_operation_is_in_progress", nil), o)
	case errors.Is(err, domain.ErrPlatformSite):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.platform_site_protected", nil), o)
	case errors.Is(err, domain.ErrPrimaryDomain):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.primary_domain_cannot_be_removed", nil), o)
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrConnectionInUse):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.this_change_conflicts_with_an_existing", nil), o)
	default:
		return corehttp.ErrorResponse(ctx, err, o)
	}
}

// permissionsWarning reports a tenant or owner that was created while the
// registered permission catalogues could not be installed.
func permissionsWarning(ctx contractshttp.Context, err error, path string) contractshttp.Response {
	corehttp.Log(ctx).Warningf("Tenant permissions were not installed: %v", err)
	message := tr(ctx, "permissions_not_installed")
	corehttp.FlashNotice(ctx, corehttp.ToneWarning, message)
	return corehttp.SuccessResponse(ctx, map[string]any{"message": message}, corehttp.ResponseOptions{Redirect: path})
}

func landlordDone(ctx contractshttp.Context, message, path string) contractshttp.Response {
	corehttp.FlashStatus(ctx, message)
	return corehttp.SuccessResponse(ctx, map[string]any{"message": message}, corehttp.ResponseOptions{Redirect: path})
}

// landlordOptions lists values as select options, labelled in sentence case.
func landlordOptions(values []string, current string, empty bool) []props.Option {
	options := []props.Option{}
	if empty {
		options = append(options, props.Option{Value: "", Label: "tenancy.none", Selected: current == ""})
	}
	for _, value := range values {
		options = append(options, props.Option{Value: value, Label: corehttp.Sentence(value), Selected: value == current})
	}
	return options
}

// SetJobs moves databases in the background when a Jobs module is present.
func (c *LandlordController) SetJobs(jobs corecontracts.JobDispatcher) { c.jobs = jobs }

// SetDatabases enables isolated tenant databases created on demand.
func (c *LandlordController) SetDatabases(databases *usecases.Databases) { c.databases = databases }

func (c *LandlordController) SetOwnerProvisioner(provision OwnerProvisioner) {
	c.ownerProvisioner = provision
}
