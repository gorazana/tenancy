package usecases

import (
	"context"
	"errors"
	"testing"

	"github.com/gorazana/tenancy/domain"
)

type countingLocks struct{ acquired int }

func (l *countingLocks) Acquire(ctx context.Context, _ string, _ bool) (context.Context, func(), error) {
	l.acquired++
	return ctx, func() {}, nil
}

// PERF-F11: a host whose tenant is already marked as moving answers busy at
// once, without waiting for (or taking) the transfer's lock; every other
// state is still decided under the lock.
func TestEnterHostRefusesAMovingTenantWithoutTheLock(t *testing.T) {
	for name, tenant := range map[string]domain.Tenant{
		"moving status":  {ID: 7, Status: domain.StatusMoving},
		"pending marker": {ID: 7, Status: domain.StatusActive, PendingConnection: "tdb_new"},
		"cleanup marker": {ID: 7, Status: domain.StatusActive, CleanupConnection: "tdb_old"},
	} {
		t.Run(name, func(t *testing.T) {
			locks := &countingLocks{}
			_, _, _, err := NewResolve(&failingTenants{tenant: &tenant}, locks).EnterHost(context.Background(), "a.example.test")
			if !errors.Is(err, domain.ErrBusy) || locks.acquired != 0 {
				t.Fatalf("err = %v after %d lock acquisitions; want ErrBusy and none", err, locks.acquired)
			}
		})
	}
	for name, tc := range map[string]struct {
		tenant domain.Tenant
		want   error
	}{
		"active":    {domain.Tenant{ID: 7, Status: domain.StatusActive}, nil},
		"suspended": {domain.Tenant{ID: 7, Status: domain.StatusSuspended}, domain.ErrForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			locks := &countingLocks{}
			_, _, release, err := NewResolve(&failingTenants{tenant: &tc.tenant}, locks).EnterHost(context.Background(), "a.example.test")
			if release != nil {
				release()
			}
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) || locks.acquired != 1 {
				t.Fatalf("err = %v after %d lock acquisitions; want %v under the lock", err, locks.acquired, tc.want)
			}
		})
	}
}
