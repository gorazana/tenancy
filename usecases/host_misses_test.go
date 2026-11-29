package usecases

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gorazana/tenancy/domain"
)

// PERF-F15d: unknown hosts are remembered briefly by the routing lookup.

// hostRepo answers FindByHost from a host map and counts lookups;
// AddDomain adds to it. It is safe for concurrent use.
type hostRepo struct {
	*tenantRepository
	mu      sync.Mutex
	hosts   map[string]uint
	err     error
	lookups int
	// during runs inside FindByHost, after the map was read.
	during func()
}

func (r *hostRepo) FindByHost(_ context.Context, host string) (*domain.Tenant, error) {
	r.mu.Lock()
	r.lookups++
	id, ok := r.hosts[host]
	err, during := r.err, r.during
	tenant := r.tenantRepository.tenant
	r.mu.Unlock()
	if during != nil {
		during()
	}
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, domain.ErrNotFound
	}
	tenant.ID = id
	return &tenant, nil
}

func (r *hostRepo) AddDomain(_ context.Context, id uint, host string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hosts[host] = id
	return nil
}

func (r *hostRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lookups
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func hostFixture() (*hostRepo, *tenantLocks, *Resolve, *testClock) {
	base, _, locks := fixture()
	repo := &hostRepo{tenantRepository: base, hosts: map[string]uint{}}
	clock := &testClock{now: time.Unix(1_000_000, 0)}
	misses := NewHostMisses(DefaultHostMissTTL)
	misses.Now = clock.Now
	resolve := NewResolve(repo, locks)
	resolve.SetHostMisses(misses)
	return repo, locks, resolve, clock
}

func TestEnterHostCachesUnknownHost(t *testing.T) {
	repo, _, resolve, clock := hostFixture()
	for range 100 {
		if _, _, _, err := resolve.EnterHost(context.Background(), "Unknown.Example.Test"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	}
	if got := repo.count(); got != 1 {
		t.Fatalf("100 requests for an unknown host made %d lookups, want 1", got)
	}
	// The cache key is the normalised host.
	if _, _, _, err := resolve.EnterHost(context.Background(), "unknown.example.test"); !errors.Is(err, domain.ErrNotFound) || repo.count() != 1 {
		t.Fatalf("normalised host: err %v after %d lookups", err, repo.count())
	}
	clock.Advance(DefaultHostMissTTL)
	if _, _, _, err := resolve.EnterHost(context.Background(), "unknown.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	if got := repo.count(); got != 2 {
		t.Fatalf("after the TTL: %d lookups, want 2", got)
	}
}

func TestEnterHostDoesNotCacheErrorsMovesOrHits(t *testing.T) {
	ctx := context.Background()
	repo, locks, resolve, _ := hostFixture()
	// An infrastructure error answers 503 every time and asks again.
	repo.err = errors.New("landlord down")
	for range 3 {
		if _, _, _, err := resolve.EnterHost(ctx, "a.example.test"); !errors.Is(err, repo.err) {
			t.Fatalf("err = %v", err)
		}
	}
	if got := repo.count(); got != 3 {
		t.Fatalf("errors made %d lookups, want 3 (not cached)", got)
	}
	repo.err = nil
	// A found host is never cached.
	repo.hosts["a.example.test"] = 7
	for range 3 {
		_, _, release, err := resolve.EnterHost(ctx, "a.example.test")
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	if got := repo.count(); got != 3+3*2 {
		t.Fatalf("found host made %d lookups, want 9", got)
	}
	// A busy tenant is not cached as unknown.
	repo.tenantRepository.tenant.Status = domain.StatusMoving
	for range 2 {
		if _, _, _, err := resolve.EnterHost(ctx, "a.example.test"); !errors.Is(err, domain.ErrBusy) {
			t.Fatalf("err = %v", err)
		}
	}
	if resolve.misses.Hit("a.example.test") || locks.held != 0 {
		t.Fatal("a busy tenant was cached or kept its lock")
	}
}

func TestRecheckUnderLockIgnoresCache(t *testing.T) {
	ctx := context.Background()
	repo, locks, resolve, _ := hostFixture()
	repo.hosts["a.example.test"] = 7
	// The domain is removed between the routing lookup and the recheck.
	repo.during = func() {
		repo.during = nil
		delete(repo.hosts, "a.example.test")
	}
	if _, _, _, err := resolve.EnterHost(ctx, "a.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if resolve.misses.Hit("a.example.test") || locks.held != 0 {
		t.Fatal("the recheck under the lock stored a miss or kept the lock")
	}
	// A cached miss never short-cuts the recheck: put the host back and
	// cache a miss for another host; the recheck still reads the repository.
	repo.hosts["a.example.test"] = 7
	resolve.misses.Add("b.example.test", resolve.misses.Gen())
	before := repo.count()
	_, _, release, err := resolve.EnterHost(ctx, "a.example.test")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if got := repo.count() - before; got != 2 {
		t.Fatalf("%d lookups, want the routing lookup and the recheck", got)
	}
}

func TestAddDomainMakesCachedHostReachable(t *testing.T) {
	ctx := context.Background()
	repo, locks, resolve, _ := hostFixture()
	manage := NewManage(repo, &tenantStorage{}, locks)
	manage.SetHostAdded(resolve.ForgetHost)
	if _, _, _, err := resolve.EnterHost(ctx, "new.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if !resolve.misses.Hit("new.example.test") {
		t.Fatal("the unknown host was not cached")
	}
	if err := manage.AddDomain(ctx, 7, "NEW.example.test"); err != nil {
		t.Fatal(err)
	}
	_, tenant, release, err := resolve.EnterHost(ctx, "new.example.test")
	if err != nil {
		t.Fatalf("a newly added domain is unreachable: %v", err)
	}
	release()
	if tenant.ID != 7 {
		t.Fatalf("tenant %d", tenant.ID)
	}
}

func TestHostMissStartedBeforeForgetIsNotStored(t *testing.T) {
	ctx := context.Background()
	repo, _, resolve, _ := hostFixture()
	// The lookup reads "not found"; the domain is added before the miss is
	// stored.
	repo.during = func() { resolve.ForgetHost("race.example.test") }
	if _, _, _, err := resolve.EnterHost(ctx, "race.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if resolve.misses.Hit("race.example.test") {
		t.Fatal("a stale miss was stored after the host was added")
	}
}

func TestHostMissesBoundedAndConcurrent(t *testing.T) {
	clock := &testClock{now: time.Unix(1_000_000, 0)}
	c := NewHostMisses(time.Second)
	c.Now = clock.Now
	c.max = 4
	for i := range 10 {
		c.Add(fmt.Sprintf("h%d.example.test", i), c.Gen())
	}
	if got := c.Len(); got != 4 {
		t.Fatalf("len = %d, want 4", got)
	}
	clock.Advance(time.Second)
	c.Add("fresh.example.test", c.Gen())
	if got := c.Len(); got != 1 {
		t.Fatalf("expired hosts were not swept: len %d", got)
	}
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			for i := range 200 {
				host := fmt.Sprintf("h%d.example.test", (g+i)%9)
				switch i % 4 {
				case 0:
					c.Add(host, c.Gen())
				case 1:
					c.Hit(host)
				case 2:
					c.Forget(host)
				default:
					clock.Advance(time.Millisecond)
				}
			}
		})
	}
	wg.Wait()
	if got := c.Len(); got > 4 {
		t.Fatalf("len = %d, over the bound", got)
	}
	if got := HostMissTTLFrom(fakeInts{}); got != DefaultHostMissTTL {
		t.Fatalf("default TTL = %s", got)
	}
	if got := HostMissTTLFrom(fakeInts{"tenancy.resolver.host_miss_ttl": 0}); got != 0 {
		t.Fatalf("zero TTL = %s", got)
	}
}

type fakeInts map[string]int

func (f fakeInts) GetInt(key string, defaults ...int) int {
	if value, ok := f[key]; ok {
		return value
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return 0
}

func TestNilHostMissesKeepsBehaviour(t *testing.T) {
	ctx := context.Background()
	base, _, locks := fixture()
	repo := &hostRepo{tenantRepository: base, hosts: map[string]uint{}}
	resolve := NewResolve(repo, locks)
	for range 3 {
		if _, _, _, err := resolve.EnterHost(ctx, "unknown.example.test"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	}
	if got := repo.count(); got != 3 {
		t.Fatalf("%d lookups without a cache, want 3", got)
	}
	resolve.ForgetHost("unknown.example.test") // no cache: no panic
	disabled := NewHostMisses(0)
	resolve.SetHostMisses(disabled)
	for range 2 {
		_, _, _, _ = resolve.EnterHost(ctx, "unknown.example.test")
	}
	if got := repo.count(); got != 5 || disabled.Len() != 0 {
		t.Fatalf("a zero TTL cached: %d lookups, %d entries", got, disabled.Len())
	}
}

// A full cache sweeps at most once per second, so a flood of new hosts never
// scans the map on every Add (PERF-F15d review).
func TestHostMissesFullCacheSweepsAtMostOncePerGap(t *testing.T) {
	clock := &testClock{now: time.Unix(1_000_000, 0)}
	c := NewHostMisses(2 * time.Second)
	c.Now = clock.Now
	c.max = 4
	for i := range 4 {
		c.Add(fmt.Sprintf("h%d.example.test", i), c.Gen())
	}
	clock.Advance(1500 * time.Millisecond)
	c.Add("early.example.test", c.Gen()) // sweeps; nothing has expired
	clock.Advance(700 * time.Millisecond)
	c.Add("between.example.test", c.Gen()) // all expired, but no sweep yet
	if got := c.Len(); got != 4 || c.Hit("between.example.test") {
		t.Fatalf("swept again inside the gap: len %d", got)
	}
	clock.Advance(300 * time.Millisecond)
	c.Add("after.example.test", c.Gen())
	if got := c.Len(); got != 1 || !c.Hit("after.example.test") {
		t.Fatalf("no sweep after the gap: len %d", got)
	}
}
