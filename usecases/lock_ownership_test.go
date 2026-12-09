package usecases

import (
	"context"
	"testing"

	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

// PERF-004: nested locks share their owner's session only when the work runs
// with the context Acquire returned. These fakes mark that context.
type ownerMark struct{}

type owningLocks struct{ seen []any }

func (l *owningLocks) Acquire(ctx context.Context, key string, _ bool) (context.Context, func(), error) {
	l.seen = append(l.seen, ctx.Value(ownerMark{}))
	return context.WithValue(ctx, ownerMark{}, key), func() {}, nil
}

func TestResolveReturnsLockOwnership(t *testing.T) {
	locks := &owningLocks{}
	repo, _, _ := fixture()
	tenants := NewTenants(NewResolve(repo, locks), repo, nil, func() string { return ModeMulti }, func() uint { return 0 })
	scoped, release, err := tenants.Enter(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	if scoped.Value(ownerMark{}) != "tenant:7" {
		t.Fatal("Enter scope lost the lock owner's context")
	}
	if scope := kernelscope.From(scoped); uint(scope.Tenant) != 7 {
		t.Fatal("Enter scope missing")
	}
	if store, ok := contracts.Store(scoped); !ok || store != "shared" {
		t.Fatalf("Enter selected store %q, %v", store, ok)
	}
	if tenant, ok := Entered(scoped); !ok || tenant.ID != 7 {
		t.Fatal("Enter did not carry the tenant it read under the lock")
	}
}

func TestRestoreOperationPassesOwnershipButNotLockDeadline(t *testing.T) {
	locks := &owningLocks{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Restores{Locks: locks}.WithOperation(ctx, "synthetic-op", false, func(inner context.Context) error {
		if inner.Value(ownerMark{}) != "restore-operation:synthetic-op" {
			t.Fatal("restore operation callback lost the lock owner's context")
		}
		if inner.Err() != nil {
			t.Fatal("callback inherited the no-wait acquisition deadline")
		}
		if _, ok := inner.Deadline(); ok {
			t.Fatal("callback inherited the no-wait acquisition deadline")
		}
		// Nested acquisitions see the owner.
		_, release, err := locks.Acquire(inner, "tenant:7", true)
		release()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if locks.seen[1] != "restore-operation:synthetic-op" {
		t.Fatalf("nested lock did not see its owner: %v", locks.seen)
	}
	// The callback still follows the caller's cancellation.
	_ = Restores{Locks: locks}.WithOperation(ctx, "synthetic-op-2", true, func(inner context.Context) error {
		cancel()
		if inner.Err() != context.Canceled {
			t.Fatal("callback ignores the caller's cancellation")
		}
		return nil
	})
}
