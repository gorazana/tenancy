package middleware

import (
	"context"
	"errors"
	"fmt"
	nethttp "net/http"
	"strings"
	"testing"

	contractshttp "github.com/goravel/framework/contracts/http"
	mockshttp "github.com/goravel/framework/mocks/http"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
)

// MAINT-010: infrastructure failures answer 503, never an authorization
// denial; genuinely refused tenants keep 403.
func TestResolutionFailureClassifiesCauses(t *testing.T) {
	for _, tc := range []struct {
		err     error
		status  int
		outcome string
		reason  string
	}{
		{domain.ErrForbidden, 403, corecontracts.AuditDenied, "tenant_unavailable"},
		{domain.ErrBusy, 503, corecontracts.AuditFailed, "tenant_busy"},
		{domain.ErrRestoreInProgress, 503, corecontracts.AuditFailed, "tenant_busy"},
		{fmt.Errorf("%w: synthetic", domain.ErrLockCapacity), 503, corecontracts.AuditFailed, "lock_capacity"},
		{errors.New("synthetic lock pool outage"), 503, corecontracts.AuditFailed, "resolution_error"},
		{fmt.Errorf("lookup: %w", errors.New("synthetic database outage")), 503, corecontracts.AuditFailed, "resolution_error"},
	} {
		status, outcome, reason := ResolutionFailure(tc.err)
		if status != tc.status || outcome != tc.outcome || reason != tc.reason {
			t.Errorf("%v: %d %s %s, want %d %s %s", tc.err, status, outcome, reason, tc.status, tc.outcome, tc.reason)
		}
	}
}

// PERF-F2: only refusals are audited; infrastructure failures are a
// rate-limited warning without the host, and every 503 says when to retry.
func TestOnlyRefusalsAreAudited(t *testing.T) {
	if !auditable(corecontracts.AuditDenied) || auditable(corecontracts.AuditFailed) {
		t.Fatal("auditable")
	}
	for _, err := range []error{domain.ErrBusy, domain.ErrLockCapacity, errors.New("synthetic database outage")} {
		if _, outcome, _ := ResolutionFailure(err); auditable(outcome) {
			t.Errorf("%v is audited", err)
		}
	}
}

func TestInfrastructureResolutionFailureLogsWithoutHostOrAudit(t *testing.T) {
	var sources []string
	previous := logUnavailable
	logUnavailable = func(_ context.Context, source string, _ error) { sources = append(sources, source) }
	defer func() { logUnavailable = previous }()
	ctx := mockshttp.NewContext(t) // any audit or host log call would be unexpected
	resolutionFailed(ctx, "tenant.example.test", corecontracts.AuditFailed, "lock_capacity", domain.ErrLockCapacity)
	if len(sources) != 1 || strings.Contains(sources[0], "example.test") || !strings.Contains(sources[0], "lock_capacity") {
		t.Fatalf("logged %q", sources)
	}
}

func TestRetryLaterSetsRetryAfter(t *testing.T) {
	ctx := mockshttp.NewContext(t)
	response := mockshttp.NewContextResponse(t)
	ctx.EXPECT().Response().Return(response)
	response.EXPECT().Header("Retry-After", "5").Return(response).Once()
	retryLater(ctx)
}

// domainsRequest is a mocked request for tenant.example.test whose context
// error is ctxErr; resolution answers err.
func domainsRequest(t *testing.T, ctxErr, err error) (*mockshttp.Context, *mockshttp.ContextRequest, *[]string) {
	t.Helper()
	var sources []string
	previousLog, previousHosts, previousResolver := logUnavailable, landlordDomains, hostResolver
	logUnavailable = func(_ context.Context, source string, _ error) { sources = append(sources, source) }
	landlordDomains = func() []string { return []string{"admin.example.test"} }
	hostResolver = func() (hostEnterer, error) {
		return func(context.Context, string) (context.Context, *domain.Tenant, func(), error) {
			return nil, nil, nil, err
		}, nil
	}
	t.Cleanup(func() { logUnavailable, landlordDomains, hostResolver = previousLog, previousHosts, previousResolver })
	ctx := mockshttp.NewContext(t)
	request := mockshttp.NewContextRequest(t)
	ctx.EXPECT().Request().Return(request)
	request.EXPECT().Origin().Return(&nethttp.Request{Host: "tenant.example.test"})
	base, cancel := context.WithCancel(context.Background())
	if ctxErr != nil {
		cancel()
	} else {
		t.Cleanup(cancel)
	}
	ctx.EXPECT().Context().Return(base).Maybe()
	ctx.EXPECT().Err().Return(ctxErr).Maybe()
	return ctx, request, &sources
}

// A client that went away while its tenant was resolved gets a bare 503:
// no audit row, no log line (any audit or log call is unexpected here).
func TestDomainsCancelledResolutionIsSilent(t *testing.T) {
	ctx, request, sources := domainsRequest(t, context.Canceled, fmt.Errorf("lock: %w", context.Canceled))
	request.EXPECT().AbortWithStatus(503).Once()
	Domains().Handle(ctx)
	if len(*sources) != 0 {
		t.Fatalf("logged %q", *sources)
	}
}

// An infrastructure failure answers 503 with Retry-After and one warning,
// with no audit row.
func TestDomainsInfrastructureFailureIs503WithoutAudit(t *testing.T) {
	ctx, request, sources := domainsRequest(t, nil, domain.ErrLockCapacity)
	response := mockshttp.NewContextResponse(t)
	ctx.EXPECT().Response().Return(response)
	response.EXPECT().Header("Retry-After", "5").Return(response).Once()
	request.EXPECT().AbortWithStatusJson(503, contractshttp.Json{"message": "This workspace is currently unavailable."}).Once()
	Domains().Handle(ctx)
	if len(*sources) != 1 {
		t.Fatalf("logged %q", *sources)
	}
}

// hostRequest is a mocked request for host whose context is alive.
func hostRequest(t *testing.T, host string) (*mockshttp.Context, *mockshttp.ContextRequest) {
	t.Helper()
	ctx := mockshttp.NewContext(t)
	request := mockshttp.NewContextRequest(t)
	ctx.EXPECT().Request().Return(request)
	request.EXPECT().Origin().Return(&nethttp.Request{Host: host})
	ctx.EXPECT().Context().Return(context.Background()).Maybe()
	ctx.EXPECT().Err().Return(nil).Maybe()
	return ctx, request
}

// PERF-F15c (PA-24): the landlord host set is boot configuration, read once
// per middleware instead of once per request; landlord hosts never reach the
// tenant resolver.
func TestDomainsReadsLandlordHostsOnce(t *testing.T) {
	previousHosts, previousResolver := landlordDomains, hostResolver
	t.Cleanup(func() { landlordDomains, hostResolver = previousHosts, previousResolver })
	reads := 0
	landlordDomains = func() []string { reads++; return []string{"Admin.Example.Test"} }
	hostResolver = func() (hostEnterer, error) {
		t.Error("a landlord host reached the tenant resolver")
		return nil, errors.New("unexpected")
	}
	handler := Domains()
	for range 3 {
		ctx, request := hostRequest(t, "admin.example.test")
		request.EXPECT().Next().Once()
		handler.Handle(ctx)
	}
	if reads != 1 {
		t.Fatalf("landlord hosts read %d times for 3 requests, want 1", reads)
	}
}

// A host outside the landlord set is still resolved on every request.
func TestDomainsUnknownHostStillResolves(t *testing.T) {
	previousHosts, previousResolver := landlordDomains, hostResolver
	t.Cleanup(func() { landlordDomains, hostResolver = previousHosts, previousResolver })
	landlordDomains = func() []string { return []string{"admin.example.test"} }
	calls := 0
	hostResolver = func() (hostEnterer, error) {
		calls++
		return func(context.Context, string) (context.Context, *domain.Tenant, func(), error) {
			return nil, nil, nil, domain.ErrNotFound
		}, nil
	}
	ctx, request := hostRequest(t, "unknown.example.test")
	request.EXPECT().AbortWithStatus(404).Once()
	Domains().Handle(ctx)
	if calls != 1 {
		t.Fatalf("resolver called %d times, want 1", calls)
	}
}
