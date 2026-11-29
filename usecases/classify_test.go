package usecases

import (
	"context"
	"errors"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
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

// MAINT-010: a database or lock failure keeps its cause and is never
// reported as an unavailable (skippable) tenant or an unknown host; a
// tenant's own state still is.
func TestTenantEntryKeepsInfrastructureFailures(t *testing.T) {
	active := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusActive}
	suspended := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusSuspended}
	moving := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusMoving}
	for name, tc := range map[string]struct {
		repo        *failingTenants
		locks       failingLocks
		unavailable bool
		cause       error
	}{
		"lookup outage": {repo: &failingTenants{err: errOutage}, cause: errOutage},
		"lock outage":   {repo: &failingTenants{tenant: active}, locks: failingLocks{err: errOutage}, cause: errOutage},
		"unknown":       {repo: &failingTenants{err: domain.ErrNotFound}, unavailable: true, cause: domain.ErrNotFound},
		"suspended":     {repo: &failingTenants{tenant: suspended}, unavailable: true, cause: domain.ErrForbidden},
		"moving":        {repo: &failingTenants{tenant: moving}, unavailable: true, cause: domain.ErrBusy},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := NewOperations(NewResolve(tc.repo, tc.locks), tc.repo).EnterTenant(context.Background(), 7)
			if !errors.Is(err, tc.cause) {
				t.Fatalf("EnterTenant lost the cause: %v", err)
			}
			if errors.Is(err, corecontracts.ErrTenantUnavailable) != tc.unavailable {
				t.Fatalf("EnterTenant = %v, unavailable want %v", err, tc.unavailable)
			}
			if tc.unavailable {
				return
			}
			_, _, _, err = NewResolve(tc.repo, tc.locks).EnterHost(context.Background(), "org.example.test")
			if !errors.Is(err, errOutage) || errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("EnterHost = %v, want the outage, not an unknown host", err)
			}
		})
	}
}
