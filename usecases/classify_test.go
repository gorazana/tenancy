package usecases

import (
	"context"
	"errors"
	"testing"

	securityfake "github.com/gorazana/core/contracts/security/fake"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

var errOutage = errors.New("synthetic database outage")

type failingTenants struct {
	contracts.Repository
	tenant *domain.Tenant
	err    error
}

func (r *failingTenants) Get(context.Context, uint) (*domain.Tenant, error) {
	if r.err != nil {
		return nil, r.err
	}
	v := *r.tenant
	return &v, nil
}
func (r *failingTenants) FindByHost(context.Context, string) (*domain.Tenant, error) {
	return r.Get(context.Background(), 0)
}

type failingLocks struct{ err error }

func (l failingLocks) Acquire(ctx context.Context, _ string, _ bool) (context.Context, func(), error) {
	if l.err != nil {
		return nil, nil, l.err
	}
	return ctx, func() {}, nil
}

// MAINT-010: a database or lock failure keeps its cause and is Unavailable,
// never NotFound or Forbidden; a tenant's own state has its own kind.
func TestTenantEntryKeepsInfrastructureFailures(t *testing.T) {
	active := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusActive}
	suspended := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusSuspended}
	moving := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusMoving}
	for name, tc := range map[string]struct {
		repo  *failingTenants
		locks failingLocks
		kind  errs.Kind
		cause error
	}{
		"lookup outage": {repo: &failingTenants{err: errOutage}, kind: errs.Unavailable, cause: errOutage},
		"lock outage":   {repo: &failingTenants{tenant: active}, locks: failingLocks{err: errOutage}, kind: errs.Unavailable, cause: errOutage},
		"unknown":       {repo: &failingTenants{err: domain.ErrNotFound}, kind: errs.NotFound, cause: domain.ErrNotFound},
		"suspended":     {repo: &failingTenants{tenant: suspended}, kind: errs.Forbidden, cause: domain.ErrForbidden},
		"moving":        {repo: &failingTenants{tenant: moving}, kind: errs.Unavailable, cause: domain.ErrBusy},
	} {
		t.Run(name, func(t *testing.T) {
			tenants := NewTenants(NewResolve(tc.repo, tc.locks), tc.repo, nil, func() string { return ModeMulti }, func() uint { return 0 })
			_, _, err := tenants.Enter(context.Background(), 7)
			if !errors.Is(err, tc.cause) || errs.KindOf(err) != tc.kind {
				t.Fatalf("Enter = %v (kind %v); want cause %v, kind %v", err, errs.KindOf(err), tc.cause, tc.kind)
			}
			if tc.repo.err != errOutage {
				return
			}
			_, _, err = tenants.EnterHost(context.Background(), &securityfake.Request{HostName: "org.example.test"})
			if !errors.Is(err, errOutage) || errs.KindOf(err) != errs.Unavailable {
				t.Fatalf("EnterHost = %v, want the outage as Unavailable, not an unknown host", err)
			}
		})
	}
}
