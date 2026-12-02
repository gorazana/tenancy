package usecases

import (
	"context"
	"errors"
	"fmt"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Operations implements the core TenantOperations port for jobs and commands
// in other modules. It enters a tenant exactly as the domain middleware does:
// the shared operation lock is held until the caller releases it.
type Operations struct {
	resolve *Resolve
	tenants contracts.Repository
}

var (
	_ corecontracts.TenantOperations = (*Operations)(nil)
	_ corecontracts.TenantPages      = (*Operations)(nil)
)

func NewOperations(resolve *Resolve, tenants contracts.Repository) *Operations {
	return &Operations{resolve: resolve, tenants: tenants}
}

// EnterTenant resolves the tenant, checks its status and licence, and returns
// a context carrying its trusted scope.
func (o *Operations) EnterTenant(ctx context.Context, tenantID uint) (context.Context, func(), error) {
	if tenantID == 0 {
		return nil, nil, corecontracts.ErrTenantUnavailable
	}
	owned, tenant, release, err := o.resolve.EnterTenant(ctx, tenantID)
	if err != nil {
		// MAINT-010: only a tenant that is genuinely unknown, suspended,
		// outside its licence or moving is "unavailable" (callers skip it);
		// a lock or database failure keeps its cause and is reported.
		if Unavailable(err) {
			return nil, nil, fmt.Errorf("%w: %w", corecontracts.ErrTenantUnavailable, err)
		}
		return nil, nil, fmt.Errorf("entering tenant %d: %w", tenantID, err)
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(owned, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	return scoped, release, nil
}

// Unavailable reports whether err is a tenant's own state (unknown,
// suspended, outside its licence, moving or being restored) rather than an
// infrastructure failure.
func Unavailable(err error) bool {
	for _, state := range []error{domain.ErrNotFound, domain.ErrForbidden, domain.ErrBusy, domain.ErrRestoreInProgress} {
		if errors.Is(err, state) {
			return true
		}
	}
	return false
}

// Tenants lists every tenant that is not archived.
func (o *Operations) Tenants(ctx context.Context) ([]uint, error) {
	tenants, err := o.tenants.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []uint
	for _, tenant := range tenants {
		if tenant.Status != domain.StatusArchived {
			ids = append(ids, tenant.ID)
		}
	}
	return ids, nil
}

// tenantPages is the optional keyset listing of the tenant repository.
type tenantPages interface {
	IDsAfter(ctx context.Context, after uint, limit int) ([]uint, error)
}

// TenantsAfter lists at most limit IDs of tenants that are not archived and
// whose ID is greater than after, in ascending order (PERF-015).
func (o *Operations) TenantsAfter(ctx context.Context, after uint, limit int) ([]uint, error) {
	if limit <= 0 {
		return nil, nil
	}
	if pages, ok := o.tenants.(tenantPages); ok {
		return pages.IDsAfter(ctx, after, limit)
	}
	all, err := o.Tenants(ctx)
	if err != nil {
		return nil, err
	}
	ids := []uint{}
	for _, id := range all {
		if id > after && len(ids) < limit {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
