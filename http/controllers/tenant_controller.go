package controllers

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	contractshttp "github.com/goravel/framework/contracts/http"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/requestcontext"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
)

type Controller struct {
	admin     *usecases.Administration
	manage    *usecases.Manage
	resolve   *usecases.Resolve
	transfer  *usecases.Transfer
	databases *usecases.Databases
	migrate   *usecases.Migrate
	landlord  map[string]bool
}

// SetAdministration routes tenant creation through Administration.Create,
// the only creation use case (ADR-23 R62.3).
func (c *Controller) SetAdministration(admin *usecases.Administration) { c.admin = admin }

// SetDatabases routes transfers through isolated-database management, so a
// tenant's former platform database is deleted after it moves out.
func (c *Controller) SetDatabases(databases *usecases.Databases) { c.databases = databases }

func NewController(manage *usecases.Manage, resolve *usecases.Resolve, transfer *usecases.Transfer, migrate *usecases.Migrate, landlord map[string]bool) *Controller {
	return &Controller{manage: manage, resolve: resolve, transfer: transfer, migrate: migrate, landlord: landlord}
}

// operator returns the signed-in landlord operator on a configured landlord
// host. Tenant hosts never reach here authenticated (SignedInOperator rejects
// tenant scope); the host check is defence in depth, as in LandlordController.
func (c *Controller) operator(ctx contractshttp.Context) (uint, contractshttp.Response) {
	id, err := middleware.SignedInOperator(ctx)
	if err != nil {
		return 0, corehttp.UnauthorizedResponse(ctx)
	}
	host, err := domain.NormalizeHost(ctx.Request().Origin().Host)
	if err != nil || (len(c.landlord) > 0 && !c.landlord[host]) {
		return 0, corehttp.NotFoundResponse(ctx)
	}
	return id, nil
}
func (c *Controller) authorize(ctx contractshttp.Context, ability string) contractshttp.Response {
	if _, denied := c.operator(ctx); denied != nil {
		return denied
	}
	if !middleware.Allowed(ctx, ability) {
		return corehttp.ForbiddenResponse(ctx)
	}
	return nil
}
func failure(ctx contractshttp.Context, err error) contractshttp.Response {
	switch {
	case errors.Is(err, domain.ErrInvalid):
		return corehttp.ValidationResponse(ctx)
	case errors.Is(err, domain.ErrNotFound):
		return corehttp.NotFoundResponse(ctx)
	case errors.Is(err, domain.ErrForbidden):
		return corehttp.ForbiddenResponse(ctx)
	case errors.Is(err, domain.ErrPlatformSite):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.platform_site_protected", nil))
	case errors.Is(err, domain.ErrPrimaryDomain):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.primary_domain_cannot_be_removed", nil))
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrConnectionInUse):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.the_tenant_state_or_database_assignment", nil))
	case errors.Is(err, domain.ErrRestoreInProgress):
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.restore_in_progress", nil), corehttp.ResponseOptions{})
	case errors.Is(err, domain.ErrBusy), errors.Is(err, domain.ErrLockCapacity), errors.Is(err, context.DeadlineExceeded):
		return corehttp.FailedResponse(ctx, 503, corehttp.Text(ctx, "tenancy.the_tenant_is_temporarily_unavailable_try", nil))
	default:
		return corehttp.ErrorResponse(ctx, err)
	}
}
func (c *Controller) List(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.tenants.view"); denied != nil {
		return denied
	}
	tenants, err := c.manage.List(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	ids := make([]uint, 0, len(tenants))
	for _, tenant := range tenants {
		ids = append(ids, tenant.ID)
	}
	domains, err := c.manage.Domains(ctx, ids...)
	if err != nil {
		return failure(ctx, err)
	}
	result := make([]tenantJSON, 0, len(tenants))
	for _, tenant := range tenants {
		result = append(result, newTenantJSON(tenant, domains[tenant.ID]))
	}
	return corehttp.SuccessResponse(ctx, props.APITenants{Tenants: result})
}

// Create creates a tenant with its web address and, when named, invites
// its owner (ADR-23 R62.3). The response carries the owner invitation; its
// link only for a person (R62.1).
func (c *Controller) Create(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.tenants.create"); denied != nil {
		return denied
	}
	var input requests.Create
	if requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	// Owner fields need tenancy.owners.manage; without it nothing is created.
	if strings.TrimSpace(input.OwnerName+input.OwnerEmail) != "" && !middleware.Allowed(ctx, "tenancy.owners.manage") {
		return corehttp.ForbiddenResponse(ctx)
	}
	actor, _ := middleware.SignedInOperator(ctx)
	if input.OperatorID == 0 {
		input.OperatorID = actor
	}
	// Naming another operator grants them access: that is a membership
	// change and needs its own ability (SEC-012).
	if input.OperatorID != actor && !middleware.Allowed(ctx, "tenancy.members.create") {
		return corehttp.ForbiddenResponse(ctx)
	}
	if strings.TrimSpace(input.Host) == "" {
		return corehttp.ValidationResponse(ctx, corehttp.ResponseOptions{Errors: map[string]string{"host": corehttp.Text(ctx, "tenancy.enter_an_exact_tenant_domain_that", nil)}})
	}
	if c.admin == nil {
		return failure(ctx, errors.New("tenant administration is unavailable"))
	}
	tenant, outcome, err := c.admin.Create(ctx, usecases.TenantInput{Name: input.Name, Slug: input.Slug, Host: input.Host, OperatorID: input.OperatorID, OwnerName: input.OwnerName, OwnerEmail: input.OwnerEmail})
	if tenant == nil {
		return apiCreateFailure(ctx, err)
	}
	created := props.APICreatedTenant{Tenant: tenant}
	if outcome.Status != usecases.OwnerNone {
		invitation := ownerInvitationJSON(ctx, outcome, strings.TrimSpace(input.OwnerEmail))
		created.OwnerInvitation = &invitation
		if outcome.Status == usecases.OwnerNotSent {
			corehttp.Log(ctx).Warningf("Tenant %d owner was not invited: %s", tenant.ID, outcome.Reason)
		}
	}
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		// The tenant exists: report it with the warning rather than a failure.
		corehttp.Log(ctx).Warningf("Tenant %d permissions were not installed: %v", tenant.ID, err)
		created.Warning = err.Error()
	} else if err != nil {
		return failure(ctx, err)
	}
	return corehttp.CreatedResponse(ctx, created)
}

// apiCreateFailure answers a creation that saved nothing: a taken host is
// 409 and an invalid field 422 naming it.
func apiCreateFailure(ctx contractshttp.Context, err error) contractshttp.Response {
	if errs.Is(err, "tenancy.host.taken") {
		return corehttp.FailedResponse(ctx, 409, corehttp.Text(ctx, "tenancy.host_taken", nil), corehttp.ResponseOptions{Errors: map[string]string{"host": corehttp.Text(ctx, "tenancy.host_taken", nil)}})
	}
	if typed := errs.From(err); typed != nil && errors.Is(err, domain.ErrInvalid) && len(typed.Fields) > 0 {
		fields := map[string]string{}
		for _, field := range typed.Fields {
			fields[field.Path] = corehttp.Text(ctx, "core.error_invalid", nil)
		}
		return corehttp.ValidationResponse(ctx, corehttp.ResponseOptions{Errors: fields})
	}
	return failure(ctx, err)
}
func (c *Controller) Show(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.tenants.view"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.ValidationResponse(ctx)
	}
	tenant, err := c.manage.Get(ctx, id)
	if err != nil {
		return failure(ctx, err)
	}
	domains, err := c.manage.Domains(ctx, id)
	if err != nil {
		return failure(ctx, err)
	}
	return corehttp.SuccessResponse(ctx, props.APITenantRecord{Tenant: newTenantJSON(*tenant, domains[id])})
}

// tenantJSON is a tenant with its domains for landlord JSON clients:
// primary_domain is the canonical host links use ("" without domains) and
// each domain carries its primary flag.
type tenantJSON = props.APITenant

func newTenantJSON(tenant domain.Tenant, domains []domain.Domain) tenantJSON {
	primary, _ := domain.CanonicalHost(domains)
	if domains == nil {
		domains = []domain.Domain{}
	}
	return tenantJSON{Tenant: tenant, PrimaryDomain: primary, Domains: domains}
}
func (c *Controller) Domain(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.domains.create"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	var input requests.Domain
	if err != nil || requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	host, err := domain.NormalizeHost(input.Host)
	if err != nil || c.landlord[host] {
		return corehttp.ValidationResponse(ctx)
	}
	if err = c.manage.AddDomain(ctx, id, host); err != nil {
		return failure(ctx, err)
	}
	return corehttp.NoContentResponse(ctx)
}
func (c *Controller) Member(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.members.create"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	var input requests.Member
	if err != nil || requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	if err = c.manage.AddMember(ctx, id, input.UserID); err != nil {
		return failure(ctx, err)
	}
	return corehttp.NoContentResponse(ctx)
}
func (c *Controller) Status(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	var input requests.Status
	if err != nil || requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	if err = c.manage.SetStatus(ctx, id, input.Status); err != nil {
		return failure(ctx, err)
	}
	return corehttp.NoContentResponse(ctx)
}
func (c *Controller) Transfer(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.databases.transfer"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	var input requests.Transfer
	if err != nil || requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	// Detach first: a timeout derived from the pooled request wrapper would
	// watch it from another goroutine (RACE-01).
	bounded, cancel := context.WithTimeout(requestcontext.Detach(ctx), 10*time.Minute)
	defer cancel()
	if c.databases != nil {
		_, err = c.databases.Transfer(bounded, id, input.Connection)
	} else {
		err = c.transfer.Execute(bounded, id, input.Connection)
	}
	if errors.Is(err, usecases.ErrUnknownDestination) {
		return corehttp.ValidationResponse(ctx)
	}
	if err != nil {
		return failure(ctx, err)
	}
	return corehttp.NoContentResponse(ctx)
}
func (c *Controller) Migrate(ctx contractshttp.Context) contractshttp.Response {
	if denied := c.authorize(ctx, "tenancy.databases.migrate"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.ValidationResponse(ctx)
	}
	if err = c.migrate.Execute(ctx, id); err != nil {
		return failure(ctx, err)
	}
	return corehttp.NoContentResponse(ctx)
}
func (c *Controller) Memberships(ctx contractshttp.Context) contractshttp.Response {
	userID, denied := c.operator(ctx)
	if denied != nil {
		return denied
	}
	tenants, err := c.manage.ListForUser(ctx, userID)
	if err != nil {
		return failure(ctx, err)
	}
	result := make([]props.APITenantSummary, 0, len(tenants))
	for _, tenant := range tenants {
		result = append(result, summary(&tenant))
	}
	return corehttp.SuccessResponse(ctx, props.APIMemberships{Tenants: result})
}
func (c *Controller) Select(ctx contractshttp.Context) contractshttp.Response {
	userID, denied := c.operator(ctx)
	if denied != nil {
		return denied
	}
	var input requests.Select
	if requests.Decode(ctx, &input) != nil {
		return corehttp.ValidationResponse(ctx)
	}
	tenant, release, err := c.resolve.Enter(ctx, input.TenantID, userID)
	if err != nil {
		return failure(ctx, err)
	}
	defer release()
	ctx.Request().Session().Put(middleware.SelectionKey, strconv.FormatUint(uint64(tenant.ID), 10))
	return corehttp.SuccessResponse(ctx, props.APISelection{Tenant: summary(tenant)})
}
func summary(tenant *domain.Tenant) props.APITenantSummary {
	return props.APITenantSummary{ID: tenant.ID, Name: tenant.Name, Slug: tenant.Slug, Status: tenant.Status}
}
func (c *Controller) Current(ctx contractshttp.Context) contractshttp.Response {
	tenant, ok := middleware.Current(ctx)
	if !ok {
		return corehttp.NotFoundResponse(ctx)
	}
	return corehttp.SuccessResponse(ctx, props.APISelection{Tenant: summary(tenant)})
}
