package usecases

import (
	"context"
	"fmt"
	"strings"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type Transfer struct {
	Recorder
	tenants contracts.Repository
	storage contracts.Storage
	locks   contracts.Locks
}

func NewTransfer(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks) *Transfer {
	return &Transfer{tenants: tenants, storage: storage, locks: locks}
}
func lockKey(id uint) string { return fmt.Sprintf("tenant:%d", id) }

// Execute fences request traffic while copying. Persistent move/cleanup markers
// support retry after interruption without switching traffic to partial data.
// Execute moves a tenant's records and records the outcome. Connection names
// are storage coordinates and are not recorded.
func (a *Transfer) Execute(ctx context.Context, tenantID uint, target string) error {
	return a.done(ctx, "database.transferred", "tenant", tenantID, "", a.execute(ctx, tenantID, target), nil, nil)
}

func (a *Transfer) execute(ctx context.Context, tenantID uint, target string) error {
	target = strings.TrimSpace(target)
	if tenantID == 0 || target == "" || len(target) > 100 {
		return domain.ErrInvalid
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(tenantID), true)
	if err != nil {
		return err
	}
	defer release()
	if err := checkRestore(ctx, a.tenants, tenantID); err != nil {
		return err
	}
	tenant, err := a.tenants.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	if tenant.Status == domain.StatusSuspended {
		return domain.ErrForbidden
	}
	if tenant.CleanupConnection != "" {
		if tenant.Status != domain.StatusActive || target != tenant.Connection {
			return domain.ErrBusy
		}
		return a.finishCleanup(ctx, tenant)
	}
	resume := tenant.Status == domain.StatusMoving
	if resume {
		if tenant.PendingConnection != target {
			return domain.ErrConflict
		}
	} else if tenant.Status != domain.StatusActive {
		return domain.ErrBusy
	} else if tenant.Connection == target {
		return nil
	}
	if err = a.storage.Migrate(ctx, target); err != nil {
		return fmt.Errorf("prepare tenant destination: %w", err)
	}
	targetIdentity, err := a.storage.Identity(ctx, target)
	if err != nil {
		return fmt.Errorf("identify tenant destination: %w", err)
	}
	sourceIdentity, err := a.storage.Identity(ctx, tenant.Connection)
	if err != nil {
		return fmt.Errorf("identify tenant source: %w", err)
	}
	sharedIdentity, err := a.storage.Identity(ctx, a.storage.SharedConnection())
	if err != nil {
		return fmt.Errorf("identify shared tenant storage: %w", err)
	}
	if targetIdentity == sourceIdentity || (targetIdentity == sharedIdentity && target != a.storage.SharedConnection()) {
		return fmt.Errorf("%w: tenant connections must identify distinct storage", domain.ErrConflict)
	}
	if err = a.storage.ValidateTransfer(ctx, tenant.Connection, target); err != nil {
		return fmt.Errorf("%w: %w", domain.ErrInvalid, err)
	}
	if !resume {
		empty, err := a.storage.Empty(ctx, target, tenant.ID)
		if err != nil {
			return fmt.Errorf("inspect tenant destination: %w", err)
		}
		if !empty {
			return fmt.Errorf("%w: tenant destination is not empty", domain.ErrConflict)
		}
	}
	claimIdentity := targetIdentity
	if target == a.storage.SharedConnection() {
		claimIdentity = ""
	}
	if resume {
		if claimIdentity != "" {
			if err = a.tenants.ReserveConnection(ctx, tenant.ID, claimIdentity); err != nil {
				return err
			}
		}
	} else if err = a.tenants.StartMove(ctx, tenant.ID, tenant.Version, target, claimIdentity); err != nil {
		return err
	}
	if err = a.storage.Copy(ctx, tenant.ID, tenant.Connection, target, resume); err != nil {
		return fmt.Errorf("copy tenant storage: %w", err)
	}
	if err = a.tenants.Cutover(ctx, tenant.ID, tenant.Version, target); err != nil {
		return err
	}
	tenant.CleanupConnection = tenant.Connection
	tenant.Connection = target
	tenant.Status = domain.StatusActive
	tenant.PendingConnection = ""
	tenant.Version++
	return a.finishCleanup(ctx, tenant)
}
func (a *Transfer) finishCleanup(ctx context.Context, tenant *domain.Tenant) error {
	identity := ""
	if tenant.CleanupConnection != a.storage.SharedConnection() {
		var err error
		identity, err = a.storage.Identity(ctx, tenant.CleanupConnection)
		if err != nil {
			return err
		}
	}
	if err := a.storage.Cleanup(ctx, tenant.CleanupConnection, tenant.ID); err != nil {
		return fmt.Errorf("cleanup retired tenant storage: %w", err)
	}
	return a.tenants.ClearCleanup(ctx, tenant.ID, tenant.CleanupConnection, identity)
}
