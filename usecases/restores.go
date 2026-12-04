package usecases

import (
	"context"
	"errors"
	"regexp"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type RestoreStorage interface {
	SnapshotSchemas(context.Context) ([]corecontracts.TenantTableDefinition, error)
	Migrate(context.Context, string) error
	Snapshot(context.Context, func(corecontracts.TenantSnapshotReader) error) error
	ImportSnapshot(context.Context, uint, corecontracts.TenantRestoreSource, corecontracts.TenantRestoreMarker) error
	RestoreReceipt(context.Context, corecontracts.TenantRestoreMarker) (bool, error)
	Cleanup(context.Context, string, uint) error
	Disposable(context.Context, uint, string, func(context.Context, corecontracts.TenantRestoreSession) error) error
	RecoverDisposable(context.Context, string) error
	CleanupDisposableFiles(context.Context, uint, string, func(context.Context) error) error
}

type Restores struct {
	// SingleDeployment only permits recovery into the pinned organisation.
	SingleDeployment    bool
	DefaultOrganisation uint
	Tenants             contracts.Repository
	Metadata            contracts.RestoreMetadata
	Claims              contracts.RestoreClaims
	Storage             RestoreStorage
	Locks               contracts.Locks
}

var restoreOperation = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var _ corecontracts.TenantRestores = Restores{}

func (s Restores) Schemas(ctx context.Context) ([]corecontracts.TenantTableDefinition, error) {
	if s.Storage == nil {
		return nil, errors.New("tenant restore storage is unavailable")
	}
	return s.Storage.SnapshotSchemas(ctx)
}
func (s Restores) WithTarget(ctx context.Context, request corecontracts.TenantRestoreRequest, consume func(context.Context, corecontracts.TenantRestoreSession) error) error {
	if kernelscope.From(ctx).Tenant != 0 {
		return domain.ErrForbidden
	}
	if !restoreOperation.MatchString(request.OperationID) || request.ActorID == 0 || consume == nil {
		return domain.ErrInvalid
	}
	if s.SingleDeployment && (s.DefaultOrganisation == 0 || request.TenantID != s.DefaultOrganisation) {
		return domain.ErrForbidden
	}
	if request.TenantID != 0 && !request.ConfirmReplace {
		return domain.ErrForbidden
	}
	if held, _ := ctx.Value(restoreOperationKey{}).(string); held != request.OperationID {
		return s.WithOperation(ctx, request.OperationID, true, func(locked context.Context) error { return s.WithTarget(locked, request, consume) })
	}
	id := request.TenantID
	if id == 0 {
		if s.Metadata == nil {
			return errors.New("tenant restore metadata is unavailable")
		}
		tenant, err := s.Metadata.RestoreTenant(ctx, request.OperationID, request.ActorID, !request.Recovery)
		if err != nil {
			return err
		}
		id = tenant.ID
	}
	ctx, release, err := s.Locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return err
	}
	defer release()
	tenant, err := s.Tenants.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return corecontracts.ErrRestoreTargetMissing
		}
		return err
	}
	if s.Claims != nil {
		held, claimErr := s.Claims.RestoreClaim(ctx, id)
		if claimErr != nil {
			return claimErr
		}
		if held != "" && (held != request.OperationID || !request.Recovery) {
			return domain.ErrRestoreInProgress
		}
	}
	if tenant.PendingConnection != "" || tenant.CleanupConnection != "" {
		return domain.ErrBusy
	}
	allowed := tenant.Status == domain.StatusSuspended
	if request.TenantID == 0 && request.Recovery && tenant.Status == domain.StatusActive {
		allowed = true
	}
	if !allowed {
		return domain.ErrForbidden
	}
	if s.Storage == nil {
		return errors.New("tenant restore storage is unavailable")
	}
	if s.Claims == nil {
		return errors.New("tenant restore claims are unavailable")
	}
	if err = s.Claims.Claim(ctx, id, request.OperationID); err != nil {
		return err
	}
	if !request.Recovery {
		if err = s.Storage.Migrate(ctx, tenant.Connection); err != nil {
			return err
		}
	}
	scoped := contracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(id)), tenant.Connection)
	if err = consume(scoped, &restoreSession{owner: s, tenant: tenant, request: request}); err != nil {
		return err
	}
	return s.Claims.ReleaseRestoreClaim(ctx, id, request.OperationID)
}
func (s Restores) Disposable(ctx context.Context, tenant uint, operation string, consume func(context.Context, corecontracts.TenantRestoreSession) error) error {
	if kernelscope.From(ctx).Tenant != 0 {
		return domain.ErrForbidden
	}
	if !restoreOperation.MatchString(operation) || tenant == 0 {
		return domain.ErrInvalid
	}
	ctx, release, err := s.Locks.Acquire(ctx, "restore-disposable:"+operation, true)
	if err != nil {
		return err
	}
	defer release()
	return s.Storage.Disposable(ctx, tenant, operation, consume)
}
func (s Restores) RecoverDisposable(ctx context.Context, tenant uint, operation string, consume func(context.Context) error) error {
	if !restoreOperation.MatchString(operation) {
		return domain.ErrInvalid
	}
	ctx, release, err := s.Locks.Acquire(ctx, "restore-disposable:"+operation, true)
	if err != nil {
		return err
	}
	defer release()
	return s.Storage.CleanupDisposableFiles(ctx, tenant, operation, consume)
}

type restoreSession struct {
	owner   Restores
	tenant  *domain.Tenant
	request corecontracts.TenantRestoreRequest
}

func (s *restoreSession) TenantID() uint    { return s.tenant.ID }
func (s *restoreSession) IsSuspended() bool { return s.tenant.Status == domain.StatusSuspended }
func (s *restoreSession) Import(ctx context.Context, source uint, reader corecontracts.TenantRestoreSource, marker corecontracts.TenantRestoreMarker) error {
	return s.owner.Storage.ImportSnapshot(ctx, source, reader, marker)
}
func (s *restoreSession) HasReceipt(ctx context.Context, marker corecontracts.TenantRestoreMarker) (bool, error) {
	return s.owner.Storage.RestoreReceipt(ctx, marker)
}
func (s *restoreSession) Snapshot(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
	return s.owner.Storage.Snapshot(ctx, consume)
}
func (s *restoreSession) Activate(ctx context.Context) error {
	if s.request.TenantID != 0 {
		return domain.ErrForbidden
	}
	if s.tenant.Status == domain.StatusActive {
		return nil
	}
	// Metadata writes must use the platform realm, while the exclusive tenant
	// lock remains held. The repository always uses its landlord connection.
	err := s.owner.Tenants.SetStatus(ctx, s.tenant.ID, domain.StatusActive)
	if err == nil {
		s.tenant.Status = domain.StatusActive
	}
	return err
}
func (s *restoreSession) Remove(ctx context.Context) error {
	if s.request.TenantID != 0 || s.tenant.Status != domain.StatusSuspended {
		return domain.ErrForbidden
	}
	if err := s.owner.Storage.Cleanup(ctx, s.tenant.Connection, s.tenant.ID); err != nil {
		return err
	}
	return s.owner.Metadata.DeleteRestoreTenant(ctx, s.tenant.ID, s.request.OperationID)
}

type restoreOperationKey struct{}

func (s Restores) WithOperation(ctx context.Context, operation string, wait bool, consume func(context.Context) error) error {
	if !restoreOperation.MatchString(operation) || consume == nil {
		return domain.ErrInvalid
	}
	if held, _ := ctx.Value(restoreOperationKey{}).(string); held == operation {
		return consume(ctx)
	}
	lockCtx := ctx
	cancel := func() {}
	if !wait {
		lockCtx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
	}
	owned, release, err := s.Locks.Acquire(lockCtx, "restore-operation:"+operation, true)
	cancel()
	if err != nil {
		if !wait && errors.Is(err, context.DeadlineExceeded) {
			return corecontracts.ErrRestoreBusy
		}
		return err
	}
	defer release()
	// Keep ctx's cancellation (lockCtx's no-wait deadline has ended) and the
	// lock ownership carried by owned, so nested locks share its session.
	return consume(context.WithValue(lockValues{Context: ctx, values: owned}, restoreOperationKey{}, operation))
}

// lockValues takes values (including lock ownership) from a context derived
// from the embedded one, and cancellation and deadline from the embedded one.
type lockValues struct {
	context.Context
	values context.Context
}

func (c lockValues) Value(key any) any { return c.values.Value(key) }

func (s Restores) ClaimedOperations(ctx context.Context) ([]string, error) {
	if s.Claims == nil {
		return nil, errors.New("tenant restore claims are unavailable")
	}
	return s.Claims.ClaimedOperations(ctx)
}
