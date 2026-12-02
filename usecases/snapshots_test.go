package usecases

import (
	"context"
	"errors"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type snapshotStorageFunc func(context.Context, func(corecontracts.TenantSnapshotReader) error) error

func (f snapshotStorageFunc) Snapshot(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
	return f(ctx, consume)
}
func TestSnapshotHoldsTransferLockAndReleasesAfterFailure(t *testing.T) {
	repo, _, locks := fixture()
	expected := errors.New("synthetic archive write failure")
	service := Snapshots{Tenants: repo, Locks: locks, Storage: snapshotStorageFunc(func(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
		scope := kernelscope.From(ctx)
		ok := scope.Tenant != 0
		store, selected := contracts.Store(ctx)
		if !ok || !selected || uint(scope.Tenant) != 7 || store != "shared" || locks.held != 1 || !locks.exclusive[0] {
			t.Fatal("snapshot is not fenced and scoped")
		}
		return consume(nil)
	})}
	err := service.Capture(context.Background(), 7, func(context.Context, corecontracts.TenantSnapshotReader) error {
		if locks.held != 1 {
			t.Fatal("released before consumer")
		}
		return expected
	})
	if !errors.Is(err, expected) || locks.held != 0 {
		t.Fatalf("failure/release: %v held=%d", err, locks.held)
	}
	repo.tenant.Status = domain.StatusMoving
	if err := service.Capture(context.Background(), 7, func(context.Context, corecontracts.TenantSnapshotReader) error {
		t.Fatal("moving tenant captured")
		return nil
	}); !errors.Is(err, domain.ErrBusy) || locks.held != 0 {
		t.Fatal(err)
	}
}

// Owner decision P6: an archived tenant is captured under the same lock and
// stays archived.
func TestSnapshotCapturesAnArchivedTenantWithoutChangingIt(t *testing.T) {
	repo, _, locks := fixture()
	repo.tenant.Status = domain.StatusArchived
	before := repo.tenant
	captured := false
	service := Snapshots{Tenants: repo, Locks: locks, Storage: snapshotStorageFunc(func(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
		if scope := kernelscope.From(ctx); !(scope.Tenant != 0) || uint(scope.Tenant) != 7 || locks.held != 1 || !locks.exclusive[len(locks.exclusive)-1] {
			t.Fatal("the archived tenant's snapshot is not fenced and scoped")
		}
		return consume(nil)
	})}
	if err := service.Capture(context.Background(), 7, func(context.Context, corecontracts.TenantSnapshotReader) error {
		captured = true
		return nil
	}); err != nil || !captured || locks.held != 0 {
		t.Fatalf("archived capture: %v captured=%v held=%d", err, captured, locks.held)
	}
	if repo.tenant.Status != domain.StatusArchived || repo.tenant.Version != before.Version {
		t.Fatalf("the capture changed the archived tenant: %+v", repo.tenant)
	}
}

// claimedRepository adds the durable restore fence to the in-memory repository.
type claimedRepository struct {
	*tenantRepository
	operation string
}

func (r claimedRepository) Claim(context.Context, uint, string) error { return nil }
func (r claimedRepository) ReleaseRestoreClaim(context.Context, uint, string) error {
	return nil
}
func (r claimedRepository) RestoreClaim(context.Context, uint) (string, error) {
	return r.operation, nil
}
func (r claimedRepository) ClaimedOperations(context.Context) ([]string, error) {
	return []string{r.operation}, nil
}

func TestSnapshotRefusesTenantUnderRestoreClaim(t *testing.T) {
	repo, _, locks := fixture()
	service := Snapshots{Tenants: claimedRepository{tenantRepository: repo, operation: "restore-op"}, Locks: locks, Storage: snapshotStorageFunc(func(context.Context, func(corecontracts.TenantSnapshotReader) error) error {
		t.Fatal("claimed tenant reached snapshot storage")
		return nil
	})}
	err := service.Capture(context.Background(), 7, func(context.Context, corecontracts.TenantSnapshotReader) error { return nil })
	if !errors.Is(err, domain.ErrRestoreInProgress) || locks.held != 0 {
		t.Fatalf("claimed capture: %v held=%d", err, locks.held)
	}
	service = Snapshots{Tenants: claimedRepository{tenantRepository: repo}, Locks: locks, Storage: snapshotStorageFunc(func(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
		return consume(nil)
	})}
	if err = service.Capture(context.Background(), 7, func(context.Context, corecontracts.TenantSnapshotReader) error { return nil }); err != nil {
		t.Fatalf("unclaimed capture: %v", err)
	}
}
