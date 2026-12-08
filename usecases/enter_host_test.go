package usecases

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	securityfake "github.com/gorazana/core/contracts/security/fake"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// bindingRepository maps hosts to active tenants.
type bindingRepository struct {
	contracts.Repository
	mu    sync.Mutex
	hosts map[string]uint
}

func (r *bindingRepository) FindByHost(_ context.Context, host string) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.hosts[host]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &domain.Tenant{ID: id, Status: domain.StatusActive}, nil
}

func (r *bindingRepository) Get(_ context.Context, id uint) (*domain.Tenant, error) {
	return &domain.Tenant{ID: id, Status: domain.StatusActive}, nil
}

func (r *bindingRepository) bind(host string, id uint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == 0 {
		delete(r.hosts, host)
		return
	}
	r.hosts[host] = id
}

// heldLocks counts the shared holders of each tenant lock.
type heldLocks struct {
	mu   sync.Mutex
	held map[string]int
}

func (l *heldLocks) Acquire(ctx context.Context, key string, _ bool) (context.Context, func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held[key]++
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.held[key]--
		})
	}, nil
}

func (l *heldLocks) count(id uint) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held[fmt.Sprintf("tenant:%d", id)]
}

func enterHostFixture(t *testing.T) (*Tenants, *bindingRepository, *heldLocks, *HostMisses) {
	t.Helper()
	repo := &bindingRepository{hosts: map[string]uint{"org.example.test": 7}}
	locks := &heldLocks{held: map[string]int{}}
	resolve := NewResolve(repo, locks)
	misses := NewHostMisses(time.Minute)
	resolve.SetHostMisses(misses)
	return NewTenants(resolve, repo, []string{"admin.example.test"}, func() string { return ModeMulti }, func() uint { return 0 }), repo, locks, misses
}

var orgHost = &securityfake.Request{HostName: "org.example.test"}

// ADR-23 R61.1: a host moved between the lookup and the lock is read again
// under the lock; the new owner is entered and the old lock released.
func TestEnterHostFollowsAHostMovedBeforeTheLock(t *testing.T) {
	tenants, repo, locks, _ := enterHostFixture(t)
	calls := 0
	tenants.beforeEnter = func(host string) {
		calls++
		if calls == 1 {
			repo.bind(host, 9)
		}
	}
	scoped, release, err := tenants.EnterHost(t.Context(), orgHost)
	if err != nil || kernelscope.From(scoped).Tenant != 9 {
		t.Fatalf("EnterHost = %v; want tenant 9 entered", err)
	}
	if locks.count(7) != 0 || locks.count(9) != 1 {
		t.Fatalf("locks held: 7=%d 9=%d; want 7 released and 9 held", locks.count(7), locks.count(9))
	}
	release()
	if locks.count(9) != 0 {
		t.Fatal("release kept tenant 9's lock")
	}
}

func TestEnterHostRefusesAHostThatKeepsMoving(t *testing.T) {
	tenants, repo, locks, _ := enterHostFixture(t)
	owners := []uint{9, 11}
	tenants.beforeEnter = func(host string) {
		repo.bind(host, owners[0])
		owners = owners[1:]
	}
	_, _, err := tenants.EnterHost(t.Context(), orgHost)
	if errs.KindOf(err) != errs.Unavailable || !errs.Is(err, "tenancy.host.changing") {
		t.Fatalf("EnterHost = %v; want Unavailable tenancy.host.changing", err)
	}
	for _, id := range []uint{7, 9, 11} {
		if locks.count(id) != 0 {
			t.Fatalf("tenant %d's lock is still held", id)
		}
	}
}

func TestEnterHostRefusesAHostRemovedBeforeTheLock(t *testing.T) {
	tenants, repo, locks, _ := enterHostFixture(t)
	tenants.beforeEnter = func(host string) { repo.bind(host, 0) }
	if _, _, err := tenants.EnterHost(t.Context(), orgHost); errs.KindOf(err) != errs.NotFound {
		t.Fatalf("EnterHost = %v; want NotFound", err)
	}
	if locks.count(7) != 0 {
		t.Fatal("tenant 7's lock is still held")
	}
}

// The read under the lock bypasses the negative-host cache (PERF-F15d): a
// miss cached for the host after the first lookup does not hide its owner.
func TestEnterHostReadsTheOwnerUnderTheLockWithoutTheMissCache(t *testing.T) {
	tenants, repo, locks, misses := enterHostFixture(t)
	calls := 0
	tenants.beforeEnter = func(host string) {
		calls++
		if calls == 1 {
			misses.Add(host, misses.Gen())
			repo.bind(host, 9)
		}
	}
	scoped, release, err := tenants.EnterHost(t.Context(), orgHost)
	if err != nil || kernelscope.From(scoped).Tenant != 9 || !misses.Hit("org.example.test") {
		t.Fatalf("EnterHost = %v; want tenant 9 entered despite the cached miss", err)
	}
	release()
	if locks.count(7) != 0 || locks.count(9) != 0 {
		t.Fatal("a lock is still held")
	}
}
