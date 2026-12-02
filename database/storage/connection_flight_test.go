package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database/orm"
	coredatabase "github.com/gorazana/core/database"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// PERF-F15d: tenant connections are built outside the manager lock, one
// build per name at a time (single flight), and resolver misses are cached
// briefly.

// gatedORM wraps the fixture's ORM. Connection(name) waits on the name's
// gate (if any) before it delegates, so a build can be held open without
// holding any lock; it counts builds per name and how many run at once.
type gatedORM struct {
	orm.Orm
	mu      sync.Mutex
	gates   map[string]chan struct{}
	entered map[string]chan struct{}
	builds  map[string]int
	panics  map[string]bool
	fails   map[string]bool
	active  atomic.Int32
	max     atomic.Int32
}

func gate(inner orm.Orm) *gatedORM {
	return &gatedORM{Orm: inner, gates: map[string]chan struct{}{}, entered: map[string]chan struct{}{}, builds: map[string]int{}, panics: map[string]bool{}, fails: map[string]bool{}}
}

// hold makes the next builds of name wait until the returned release is
// called; entered is closed when the first of them starts waiting.
func (g *gatedORM) hold(name string) (entered <-chan struct{}, release func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ch, in := make(chan struct{}), make(chan struct{})
	g.gates[name], g.entered[name] = ch, in
	var once sync.Once
	return in, func() { once.Do(func() { close(ch) }) }
}

func (g *gatedORM) set(flags map[string]bool, name string, on bool) {
	g.mu.Lock()
	flags[name] = on
	g.mu.Unlock()
}

func (g *gatedORM) count(name string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.builds[name]
}

func (g *gatedORM) Connection(name string) orm.Orm {
	g.mu.Lock()
	g.builds[name]++
	ch, in := g.gates[name], g.entered[name]
	panics, fails := g.panics[name], g.fails[name]
	if in != nil {
		delete(g.entered, name)
	}
	g.mu.Unlock()
	active := g.active.Add(1)
	defer g.active.Add(-1)
	for {
		seen := g.max.Load()
		if active <= seen || g.max.CompareAndSwap(seen, active) {
			break
		}
	}
	if in != nil {
		close(in)
	}
	if ch != nil {
		<-ch
	}
	if panics {
		panic("incomplete profile")
	}
	if fails {
		return nil
	}
	return g.Orm.Connection(name)
}

// countingResolver registers known records and counts every lookup.
type countingResolver struct {
	mu      sync.Mutex
	calls   map[string]int
	records map[string]domain.Database
	err     error
	during  func(name string)
	p       *Provisioner
}

func (r *countingResolver) resolve(_ context.Context, name string) (bool, error) {
	r.mu.Lock()
	r.calls[name]++
	record, ok := r.records[name]
	err, during := r.err, r.during
	r.mu.Unlock()
	if during != nil {
		during(name)
	}
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return true, r.p.Register(record)
}

func (r *countingResolver) count(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[name]
}

type flightFixture struct {
	profileFixture
	orm      *gatedORM
	resolver *countingResolver
}

func newFlightFixture(t *testing.T) flightFixture {
	t.Helper()
	f := newProfileFixture(t)
	g := gate(f.manager.database)
	f.manager.database = g
	r := &countingResolver{calls: map[string]int{}, records: map[string]domain.Database{}, p: f.provisioner}
	f.manager.SetResolver(r.resolve)
	return flightFixture{f, g, r}
}

// record adds a recorded (not yet registered) isolated SQLite database.
func (f flightFixture) record(t *testing.T) string {
	t.Helper()
	record := sqliteRecord(t.TempDir())
	f.resolver.mu.Lock()
	f.resolver.records[record.Connection] = record
	f.resolver.mu.Unlock()
	return record.Connection
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func (m *Manager) flightCount() int {
	m.connectionMu.Lock()
	defer m.connectionMu.Unlock()
	return len(m.flights)
}

func TestConcurrentFirstUseSharesOneBuild(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	var tuned atomic.Int32
	f.manager.tune = func(tuning string, _ poolSetter) {
		if tuning == name {
			tuned.Add(1)
		}
	}
	entered, release := f.orm.hold(name)
	const callers = 64
	pools := make([]*sql.DB, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			c, err := f.manager.connection(name)
			pools[i], errs[i] = c.pool, err
		})
	}
	waitFor(t, entered, "the build")
	time.Sleep(20 * time.Millisecond) // let the other callers queue on the flight
	release()
	wg.Wait()
	for i := range callers {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if pools[i] == nil || pools[i] != pools[0] {
			t.Fatalf("caller %d got pool %p, want %p", i, pools[i], pools[0])
		}
	}
	if got := f.resolver.count(name); got != 1 {
		t.Errorf("resolver ran %d times, want 1", got)
	}
	if got := f.orm.count(name); got != 1 {
		t.Errorf("built %d times, want 1", got)
	}
	if got := tuned.Load(); got != 1 {
		t.Errorf("tuned %d times, want 1", got)
	}
	if got := f.manager.flightCount(); got != 0 {
		t.Errorf("%d flights left", got)
	}
}

func TestSlowBuildDoesNotBlockCachedLookups(t *testing.T) {
	f := newFlightFixture(t)
	if _, err := f.manager.connection("shared"); err != nil {
		t.Fatal(err)
	}
	slow := f.record(t)
	entered, release := f.orm.hold(slow)
	defer release()
	building := make(chan error, 1)
	go func() {
		_, err := f.manager.connection(slow)
		building <- err
	}()
	waitFor(t, entered, "the slow build")
	done := make(chan error, 1)
	go func() {
		if _, err := f.manager.connection("shared"); err != nil {
			done <- err
			return
		}
		scope := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(1)), "shared")
		if _, err := f.manager.TenantDatabase(scope); err != nil {
			done <- err
			return
		}
		f.manager.connectionSchema("shared")
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("a cached lookup waited for another tenant's build")
	}
	release()
	if err := <-building; err != nil {
		t.Fatal(err)
	}
}

func TestManagerBuildsDifferentNamesInParallel(t *testing.T) {
	f := newFlightFixture(t)
	first, second := f.record(t), f.record(t)
	in1, release1 := f.orm.hold(first)
	in2, release2 := f.orm.hold(second)
	defer release1()
	defer release2()
	var wg sync.WaitGroup
	for _, name := range []string{first, second} {
		wg.Go(func() {
			if _, err := f.manager.connection(name); err != nil {
				t.Error(err)
			}
		})
	}
	waitFor(t, in1, "the first build")
	waitFor(t, in2, "the second build")
	if got := f.orm.max.Load(); got != 2 {
		t.Fatalf("%d builds ran at once, want 2", got)
	}
	release1()
	release2()
	wg.Wait()
}

func TestWaiterHonoursContext(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	entered, release := f.orm.hold(name)
	defer release()
	leader := make(chan error, 1)
	go func() {
		_, err := f.manager.connection(name)
		leader <- err
	}()
	waitFor(t, entered, "the build")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.manager.connectionCtx(ctx, name); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter got %v", err)
	}
	release()
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
	if _, ok := f.manager.cachedConnection(name); !ok {
		t.Fatal("the leader did not publish after a waiter left")
	}
	if _, err := f.manager.connectionCtx(ctx, name); err != nil {
		t.Fatalf("a cached lookup with a cancelled context failed: %v", err)
	}
	if got := f.orm.count(name); got != 1 {
		t.Fatalf("built %d times, want 1", got)
	}
}

func TestBuildPanicReleasesWaitersAndRetries(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	f.orm.set(f.orm.panics, name, true)
	entered, release := f.orm.hold(name)
	const callers = 8
	errs := make(chan error, callers)
	for range callers {
		go func() {
			_, err := f.manager.connection(name)
			errs <- err
		}()
	}
	waitFor(t, entered, "the build")
	release()
	for range callers {
		select {
		case err := <-errs:
			if err == nil || !strings.Contains(err.Error(), "is unavailable") {
				t.Fatalf("caller got %v, want an unavailable error", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a waiter hung after the build panicked")
		}
	}
	if got := f.manager.flightCount(); got != 0 {
		t.Fatalf("%d flights left after a panic", got)
	}
	f.orm.set(f.orm.panics, name, false)
	if _, err := f.manager.connection(name); err != nil {
		t.Fatalf("retry after a panic: %v", err)
	}
}

func TestBuildErrorIsNotCached(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	f.orm.set(f.orm.fails, name, true)
	if _, err := f.manager.connection(name); err == nil {
		t.Fatal("a failed build succeeded")
	}
	if _, ok := f.manager.cachedConnection(name); ok {
		t.Fatal("a failed build was cached")
	}
	f.orm.set(f.orm.fails, name, false)
	if _, err := f.manager.connection(name); err != nil {
		t.Fatal(err)
	}
	if got := f.orm.count(name); got != 2 {
		t.Fatalf("built %d times, want 2", got)
	}
}

func TestForgetDuringBuildDoesNotPublish(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	entered, release := f.orm.hold(name)
	leader := make(chan error, 1)
	go func() {
		_, err := f.manager.connection(name)
		leader <- err
	}()
	waitFor(t, entered, "the build")
	f.manager.forget(name)
	release()
	if err := <-leader; err == nil || !strings.Contains(err.Error(), "removed while it was being opened") {
		t.Fatalf("leader got %v", err)
	}
	if _, ok := f.manager.cachedConnection(name); ok {
		t.Fatal("a build started before forget was published")
	}
	if got := f.manager.flightCount(); got != 0 {
		t.Fatalf("%d flights left", got)
	}
}

func TestPublishNeverClosesSharedPool(t *testing.T) {
	f := newFlightFixture(t)
	name := f.record(t)
	built, err := f.manager.connection(name)
	if err != nil {
		t.Fatal(err)
	}
	// A duplicate build of the same name: Goravel hands out the same pool.
	duplicate := &connectionBuild{done: make(chan struct{}), result: built}
	f.manager.publish(name, duplicate)
	if duplicate.err != nil || duplicate.result.pool != built.pool {
		t.Fatalf("duplicate publish = %+v", duplicate)
	}
	if err := built.pool.Ping(); err != nil {
		t.Fatalf("the shared pool was closed: %v", err)
	}
	// A genuinely different pool loses and is closed.
	other, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "other.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	loser := &connectionBuild{done: make(chan struct{}), result: connection{pool: other, config: built.config}}
	f.manager.publish(name, loser)
	if loser.result.pool != built.pool {
		t.Fatal("the losing build did not adopt the published connection")
	}
	if err := other.Ping(); err == nil {
		t.Fatal("the losing pool was left open")
	}
	if err := built.pool.Ping(); err != nil {
		t.Fatalf("the published pool was closed: %v", err)
	}
}

// fakeClock is a settable time source.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestResolverMissCachedForTTL(t *testing.T) {
	f := newFlightFixture(t)
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	f.manager.misses.now = clock.Now
	unknown := domain.DatabaseConnection("00000000-0000-4000-8000-000000000001")
	for range 50 {
		if _, err := f.manager.connection(unknown); err == nil || !strings.Contains(err.Error(), "not configured") {
			t.Fatalf("unknown name: %v", err)
		}
	}
	if got := f.resolver.count(unknown); got != 1 {
		t.Fatalf("resolver ran %d times within the TTL, want 1", got)
	}
	clock.Advance(DefaultMissTTL)
	if _, err := f.manager.connection(unknown); err == nil {
		t.Fatal("unknown name validated")
	}
	if got := f.resolver.count(unknown); got != 2 {
		t.Fatalf("resolver ran %d times after the TTL, want 2", got)
	}
}

func TestResolverErrorIsUnavailableAndNotCached(t *testing.T) {
	f := newFlightFixture(t)
	f.resolver.err = errors.New("landlord down")
	name := domain.DatabaseConnection("00000000-0000-4000-8000-000000000002")
	_, err := f.manager.connection(name)
	if !coredatabase.IsUnavailable(err) || !errors.Is(err, f.resolver.err) {
		t.Fatalf("resolver failure = %v, want an unavailable error", err)
	}
	if strings.Contains(err.Error(), "landlord down") {
		t.Fatalf("resolver failure exposes its private cause: %v", err)
	}
	if _, err := f.manager.connection(name); !coredatabase.IsUnavailable(err) {
		t.Fatalf("second failure = %v", err)
	}
	if got := f.resolver.count(name); got != 2 {
		t.Fatalf("resolver ran %d times, want 2 (errors are not cached)", got)
	}
	if f.manager.misses.Hit(name) {
		t.Fatal("a resolver error was cached as a miss")
	}
}

func TestRegisterClearsMiss(t *testing.T) {
	f := newFlightFixture(t)
	record := sqliteRecord(t.TempDir())
	if _, err := f.manager.connection(record.Connection); err == nil {
		t.Fatal("an unrecorded database validated")
	}
	if !f.manager.misses.Hit(record.Connection) {
		t.Fatal("the miss was not cached")
	}
	if err := f.provisioner.Register(record); err != nil {
		t.Fatal(err)
	}
	if f.manager.misses.Hit(record.Connection) {
		t.Fatal("Register left the miss cached")
	}
	if _, err := f.manager.connection(record.Connection); err != nil {
		t.Fatalf("a registered database is unreachable: %v", err)
	}
	// The "already configured" path clears a miss too.
	f.manager.misses.Add(record.Connection, f.manager.misses.Gen())
	if err := f.provisioner.Register(record); err != nil {
		t.Fatal(err)
	}
	if f.manager.misses.Hit(record.Connection) {
		t.Fatal("a repeated Register left the miss cached")
	}
}

func TestMissRecordedAfterForgetIsDropped(t *testing.T) {
	f := newFlightFixture(t)
	name := domain.DatabaseConnection("00000000-0000-4000-8000-000000000003")
	// The registry read "not found", then the database was registered
	// before the miss was stored.
	f.resolver.during = func(name string) { f.manager.clearMiss(name) }
	if _, err := f.manager.connection(name); err == nil {
		t.Fatal("an unknown name validated")
	}
	if f.manager.misses.Hit(name) {
		t.Fatal("a miss from a lookup that started before the invalidation was stored")
	}
	f.resolver.during = nil
	if _, err := f.manager.connection(name); err == nil {
		t.Fatal("an unknown name validated")
	}
	if got := f.resolver.count(name); got != 2 {
		t.Fatalf("resolver ran %d times, want 2", got)
	}
	f.manager.forget(name)
	if f.manager.misses.Hit(name) {
		t.Fatal("forget left the miss cached")
	}
}

func TestMissCacheBounded(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	c := newMissCache(time.Second, 3)
	c.now = clock.Now
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		c.Add(name, c.Gen())
	}
	if got := c.Len(); got != 3 {
		t.Fatalf("len = %d, want 3", got)
	}
	if c.Hit("d") || !c.Hit("a") {
		t.Fatal("a full cache replaced a live entry")
	}
	clock.Advance(time.Second)
	c.Add("f", c.Gen())
	if got := c.Len(); got != 1 || !c.Hit("f") {
		t.Fatalf("expired entries were not swept: len %d", got)
	}
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			for i := range 200 {
				name := string(rune('a' + (g+i)%26))
				switch i % 4 {
				case 0:
					c.Add(name, c.Gen())
				case 1:
					c.Hit(name)
				case 2:
					c.Forget(name)
				default:
					clock.Advance(time.Millisecond)
				}
			}
		})
	}
	wg.Wait()
	if got := c.Len(); got > 3 {
		t.Fatalf("len = %d, over the bound", got)
	}
}

func TestMissCacheDisabledWithZeroTTL(t *testing.T) {
	if got := MissTTLFrom(&testConfig{values: map[string]any{}}); got != DefaultMissTTL {
		t.Fatalf("default TTL = %s", got)
	}
	if got := MissTTLFrom(&testConfig{values: map[string]any{"tenancy.resolver.miss_ttl": 0}}); got != 0 {
		t.Fatalf("zero TTL = %s", got)
	}
	f := newFlightFixture(t)
	f.manager.misses = newMissCache(0, defaultMissSize)
	name := domain.DatabaseConnection("00000000-0000-4000-8000-000000000004")
	for range 3 {
		if _, err := f.manager.connection(name); err == nil {
			t.Fatal("an unknown name validated")
		}
	}
	if got := f.resolver.count(name); got != 3 {
		t.Fatalf("resolver ran %d times with the cache off, want 3", got)
	}
	var nilCache *missCache
	nilCache.Add("x", 0)
	nilCache.Forget("x")
	if nilCache.Hit("x") {
		t.Fatal("a nil cache reported a hit")
	}
}

// A full cache sweeps at most once per second, so a flood of new names never
// scans the map on every Add (PERF-F15d review).
func TestMissCacheFullSweepsAtMostOncePerGap(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	c := newMissCache(2*time.Second, 3)
	c.now = clock.Now
	for _, name := range []string{"a", "b", "c"} {
		c.Add(name, c.Gen())
	}
	clock.Advance(1500 * time.Millisecond)
	c.Add("d", c.Gen()) // sweeps; nothing has expired
	clock.Advance(700 * time.Millisecond)
	c.Add("e", c.Gen()) // all expired, but no sweep yet
	if got := c.Len(); got != 3 || c.Hit("e") {
		t.Fatalf("swept again inside the gap: len %d", got)
	}
	clock.Advance(300 * time.Millisecond)
	c.Add("f", c.Gen())
	if got := c.Len(); got != 1 || !c.Hit("f") {
		t.Fatalf("no sweep after the gap: len %d", got)
	}
}
