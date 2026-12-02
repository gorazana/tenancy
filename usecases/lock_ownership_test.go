package usecases

import (
	"context"
	"testing"

	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/domain"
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
	active := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusActive}
	locks := &owningLocks{}
	owned, _, release, err := NewResolve(&hostRepository{answers: []*domain.Tenant{active}}, locks).EnterHost(context.Background(), "org.example.test")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if owned.Value(ownerMark{}) != "tenant:7" {
		t.Fatal("EnterHost did not return the lock owner's context")
	}
	repo, _, _ := fixture()
	scoped, release, err := NewOperations(NewResolve(repo, locks), repo).EnterTenant(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if scoped.Value(ownerMark{}) != "tenant:7" {
		t.Fatal("EnterTenant scope lost the lock owner's context")
	}
	if scope := kernelscope.From(scoped); !(scope.Tenant != 0) || uint(scope.Tenant) != 7 {
		t.Fatal("EnterTenant scope missing")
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
