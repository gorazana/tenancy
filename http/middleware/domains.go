package middleware

import (
	"context"
	"errors"
	"strconv"
	"sync"

	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

// Domains resolves the request realm before any authentication handler runs.
// Unknown hosts never fall through to the landlord account database.
//
// The landlord host list is boot configuration (tenancy.landlord_domains,
// see config/config.go), so the host set is built once per middleware on the
// first request and only read afterwards (PERF-F15c, PA-24); a change needs
// a restart. Tenant hosts are never cached: EnterHost rechecks ownership
// under the tenant lock on every request.
func Domains() contractshttp.Middleware {
	return DomainsFor(func() (string, uint) { return "multi", 0 })
}

func DomainsFor(mode func() (string, uint)) contractshttp.Middleware {
	landlord := sync.OnceValue(func() map[string]bool { return LandlordHosts(landlordDomains()) })
	return handler{signature: "tenancy.domains", handle: func(ctx contractshttp.Context) {
		host, err := domain.NormalizeHost(ctx.Request().Origin().Host)
		if err != nil {
			ctx.Request().AbortWithStatus(400)
			return
		}
		deployment, defaultID := mode()
		if deployment != "multi" && deployment != "single" {
			ctx.Request().AbortWithStatus(503)
			return
		}
		if landlord()[host] {
			ctx.Request().Next()
			return
		}
		enter, err := hostResolver()
		if err != nil {
			resolutionFailed(ctx, host, corecontracts.AuditFailed, "resolver_unavailable", err)
			retryLater(ctx)
			ctx.Request().AbortWithStatus(503)
			return
		}
		// Domain removal/reassignment uses the same tenant lock; EnterHost
		// rechecks ownership after acquiring it. The returned context carries
		// the lock's ownership, so locks nested by the request share its
		// PostgreSQL session instead of waiting for capacity (PERF-004).
		owned, tenant, release, err := enter(ctx.Context(), host)
		if errors.Is(err, domain.ErrNotFound) {
			ctx.Request().AbortWithStatus(404)
			return
		}
		if err != nil {
			if coredatabase.Aborted(ctx, err) {
				// The client went away: nothing to record or log.
				ctx.Request().AbortWithStatus(503)
				return
			}
			status, outcome, reason := ResolutionFailure(err)
			resolutionFailed(ctx, host, outcome, reason, err)
			if status == 503 {
				retryLater(ctx)
			}
			// This early outage boundary must not resolve extra settings or
			// translation services while the underlying store is unavailable.
			ctx.Request().AbortWithStatusJson(status, contractshttp.Json{"message": "This workspace is currently unavailable."})
			return
		}
		defer release()
		if deployment == "single" && (defaultID == 0 || tenant == nil || tenant.ID != defaultID) {
			ctx.Request().AbortWithStatus(404)
			return
		}
		scoped := tenancycontracts.WithStore(kernelscope.WithTenant(owned, kernelscope.TenantID(tenant.ID)), tenant.Connection)
		ctx.WithContext(context.WithValue(scoped, tenantKey{}, tenant))
		ctx.Request().Next()
	}}
}

// landlordDomains is the configured landlord hosts (a seam for tests).
var landlordDomains = func() []string {
	configured, _ := facades.Config().Get("tenancy.landlord_domains").([]string)
	return configured
}

// hostEnterer is usecases.Resolve.EnterHost.
type hostEnterer func(ctx context.Context, host string) (context.Context, *domain.Tenant, func(), error)

// hostResolver resolves the tenancy resolver (a seam for tests).
var hostResolver = func() (hostEnterer, error) {
	resolver, err := facades.Resolve[*usecases.Resolve]("tenancy.resolve")
	if err != nil {
		return nil, err
	}
	return resolver.EnterHost, nil
}

// ResolutionFailure classifies a tenant host that could not be entered
// (MAINT-010): a suspended tenant or one outside its licence is refused
// (403); a moving tenant is temporarily unavailable (503); any other failure
// (database, lock or provider outage) is an infrastructure error (503),
// never an authorization denial.
func ResolutionFailure(err error) (status int, outcome, reason string) {
	switch {
	case errors.Is(err, domain.ErrBusy), errors.Is(err, domain.ErrRestoreInProgress):
		return 503, corecontracts.AuditFailed, "tenant_busy"
	case errors.Is(err, domain.ErrForbidden):
		return 403, corecontracts.AuditDenied, "tenant_unavailable"
	case errors.Is(err, domain.ErrLockCapacity):
		return 503, corecontracts.AuditFailed, "lock_capacity"
	default:
		return 503, corecontracts.AuditFailed, "resolution_error"
	}
}

// auditable reports whether a resolution failure is recorded: only refusals
// (a suspended tenant or one outside its licence). Infrastructure failures
// (busy, lock capacity, resolution errors, no resolver) are a rate-limited
// warning and no audit write: during an outage the audit write would fail
// too and multiply the load (PERF-F2, PA-02).
func auditable(outcome string) bool { return outcome == corecontracts.AuditDenied }

// resolutionFailed records (MAINT-010) and logs a refused tenant host with
// the request's correlation ID; an infrastructure failure is logged once
// per request, limited per reason, without the host. Unknown hosts are not
// recorded: they are ordinary 404s.
func resolutionFailed(ctx contractshttp.Context, host, outcome, reason string, err error) {
	if !auditable(outcome) {
		logUnavailable(ctx, "Tenant resolution ("+reason+")", err)
		return
	}
	corehttp.Log(ctx).Warningf("Tenant resolution failed for %s (%s, correlation %s): %v", host, reason, kernelscope.From(ctx).Correlation, err)
	corehttp.Audit(ctx, corecontracts.AuditEvent{Type: "tenancy.resolution.failed", Module: "tenancy", Action: "resolution.failed", Outcome: outcome,
		ActorRealm: corecontracts.AuditAnonymous, SubjectKind: "host", SubjectLabel: host, Metadata: map[string]string{"reason": reason}})
}

// logUnavailable is corehttp.LogUnavailable (a seam for tests).
var logUnavailable = corehttp.LogUnavailable

// retryLater sets Retry-After on a 503.
func retryLater(ctx contractshttp.Context) {
	ctx.Response().Header("Retry-After", strconv.Itoa(corehttp.RetryAfterSeconds))
}
