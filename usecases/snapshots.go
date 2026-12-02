package usecases

import (
	"context"
	"errors"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type SnapshotStorage interface {
	Snapshot(context.Context, func(corecontracts.TenantSnapshotReader) error) error
}

// Snapshots is the Tenancy-owned operator boundary. Tenant availability and
// store placement are rechecked only after acquiring the transfer lock, and a
// tenant fenced by a durable restore claim is refused. Active, suspended and
// archived tenants can be captured; a capture never changes the tenant.
type Snapshots struct {
	Tenants contracts.Repository
	Locks   contracts.Locks
	Storage SnapshotStorage
}

var _ corecontracts.TenantSnapshots = Snapshots{}

func (s Snapshots) Capture(ctx context.Context, tenantID uint, consume func(context.Context, corecontracts.TenantSnapshotReader) error) error {
	if tenantID == 0 || consume == nil {
		return domain.ErrInvalid
	}
	if kernelscope.From(ctx).Tenant != 0 {
		return domain.ErrForbidden
	}
	ctx, release, err := s.Locks.Acquire(ctx, lockKey(tenantID), true)
	if err != nil {
		return err
	}
	defer release()
	// A claimed tenant holds a half-restored state (rows committed, files not
	// yet published, or a pending rollback); it must not become a backup.
	if err := checkRestore(ctx, s.Tenants, tenantID); err != nil {
		return err
	}
	tenant, err := s.Tenants.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	// An archived organisation is captured as it is: the snapshot only
	// reads, so a purge can back it up without changing its status (owner
	// decision P6). A moving one has no single store to read.
	switch tenant.Status {
	case domain.StatusActive, domain.StatusSuspended, domain.StatusArchived:
	default:
		return domain.ErrBusy
	}
	if tenant.PendingConnection != "" || tenant.CleanupConnection != "" {
		return domain.ErrBusy
	}
	if s.Storage == nil {
		return errors.New("tenant snapshot storage is unavailable")
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant.ID)), tenant.Connection)
	return s.Storage.Snapshot(scoped, func(reader corecontracts.TenantSnapshotReader) error { return consume(scoped, reader) })
}
