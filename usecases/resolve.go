package usecases

import (
	"context"
	"errors"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"time"
)

type Resolve struct {
	tenants contracts.Repository
	locks   contracts.Locks
	// misses remembers unknown hosts briefly (PERF-F15d); nil keeps every
	// lookup going to the repository.
	misses *HostMisses
}

// SetHostMisses makes Host remember unknown hosts (PERF-F15d).
func (a *Resolve) SetHostMisses(misses *HostMisses) { a.misses = misses }

// ForgetHost drops a remembered unknown host, e.g. once a domain was added,
// so it is reachable at once.
func (a *Resolve) ForgetHost(host string) {
	if normalized, err := domain.NormalizeHost(host); err == nil {
		host = normalized
	}
	a.misses.Forget(host)
}

func NewResolve(tenants contracts.Repository, locks contracts.Locks) *Resolve {
	return &Resolve{tenants: tenants, locks: locks}
}

// Enter grants a request a stable tenant connection. The caller must release
// after its final tenant operation, including streamed responses and writes.
func (a *Resolve) Enter(ctx context.Context, tenantID, userID uint) (*domain.Tenant, func(), error) {
	if tenantID == 0 || userID == 0 {
		return nil, nil, domain.ErrForbidden
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(tenantID), false)
	if err != nil {
		return nil, nil, err
	}
	success := false
	defer func() {
		if !success {
			release()
		}
	}()
	tenant, err := a.tenants.Get(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	member, err := a.tenants.IsMember(ctx, tenantID, userID)
	if err != nil {
		return nil, nil, err
	}
	if !member {
		return nil, nil, domain.ErrForbidden
	}
	if err := tenant.CheckAccessAt(time.Now()); err != nil {
		return nil, nil, err
	}
	success = true
	return tenant, release, nil
}

// Host finds the tenant that owns host, for the first lookup of
// Tenants.EnterHost. It takes no lock: EnterHost reads the owner again with
// Owner under the tenant's lock.
// An unknown host is domain.ErrNotFound; a lookup that fails for another
// reason (a database outage) keeps its cause (MAINT-010).
//
// An unknown host is remembered for a few seconds (PERF-F15d), so repeated
// requests for it answer without a query.
func (a *Resolve) Host(ctx context.Context, host string) (*domain.Tenant, error) {
	key, keyErr := domain.NormalizeHost(host)
	cacheable := keyErr == nil && a.misses != nil
	if cacheable && a.misses.Hit(key) {
		return nil, domain.ErrNotFound
	}
	gen := a.misses.Gen()
	tenant, err := a.tenants.FindByHost(ctx, host)
	if err != nil {
		if cacheable && errors.Is(err, domain.ErrNotFound) {
			a.misses.Add(key, gen)
		}
		return nil, err
	}
	return tenant, nil
}

// Owner finds the tenant that owns host without the miss cache: the read
// Tenants.EnterHost makes under the tenant's lock (ADR-23 R61.1).
func (a *Resolve) Owner(ctx context.Context, host string) (*domain.Tenant, error) {
	return a.tenants.FindByHost(ctx, host)
}

// EnterTenant resolves storage before authentication without granting any account access.
// The tenant guard independently authenticates the account inside this scope.
// The returned context carries the lock's ownership (PERF-004).
//
// A tenant already marked as moving answers domain.ErrBusy at once instead
// of waiting for the transfer's exclusive lock (PERF-F11); the lookup under
// the lock decides every other case.
func (a *Resolve) EnterTenant(ctx context.Context, tenantID uint) (context.Context, *domain.Tenant, func(), error) {
	if routed, err := a.tenants.Get(ctx, tenantID); err != nil {
		return nil, nil, nil, err
	} else if err := routed.CheckAccessAt(time.Now()); errors.Is(err, domain.ErrBusy) {
		return nil, nil, nil, err
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(tenantID), false)
	if err != nil {
		return nil, nil, nil, err
	}
	tenant, err := a.tenants.Get(ctx, tenantID)
	if err == nil {
		err = tenant.CheckAccessAt(time.Now())
	}
	if err != nil {
		release()
		return nil, nil, nil, err
	}
	return ctx, tenant, release, nil
}
