package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/tenancy/domain"
)

// PERF-F11: bounded waits, writer intent and separate budgets. advisoryServer
// is a fake PostgreSQL with the advisory-lock rules the lock code relies on:
// session-level shared and exclusive locks (a session never conflicts with
// itself), and pg_try_advisory_xact_lock_shared, released when the implicit
// transaction of its statement ends.
type advisoryServer struct {
	mu        sync.Mutex
	shared    map[int64]map[*advisoryConn]int
	exclusive map[int64]*advisoryConn
	queries   atomic.Int64
}

func newAdvisoryServer() *advisoryServer {
	return &advisoryServer{shared: map[int64]map[*advisoryConn]int{}, exclusive: map[int64]*advisoryConn{}}
}

func (s *advisoryServer) sharedFree(id int64, c *advisoryConn) bool {
	holder := s.exclusive[id]
	return holder == nil || holder == c
}

func (s *advisoryServer) exclusiveFree(id int64, c *advisoryConn) bool {
	if !s.sharedFree(id, c) {
		return false
	}
	for holder, n := range s.shared[id] {
		if holder != c && n > 0 {
			return false
		}
	}
	return true
}

type advisoryConn struct{ server *advisoryServer }
type advisoryConnector struct{ server *advisoryServer }
type advisoryDriver struct{}

func (c advisoryConnector) Connect(context.Context) (driver.Conn, error) {
	return &advisoryConn{server: c.server}, nil
}
func (advisoryConnector) Driver() driver.Driver           { return advisoryDriver{} }
func (advisoryDriver) Open(string) (driver.Conn, error)   { return nil, errors.New("use connector") }
func (*advisoryConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (*advisoryConn) Begin() (driver.Tx, error)           { return nil, errors.New("not implemented") }

// Close ends the session: PostgreSQL releases its session-level locks.
func (c *advisoryConn) Close() error {
	s := c.server
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, holder := range s.exclusive {
		if holder == c {
			delete(s.exclusive, id)
		}
	}
	for _, holders := range s.shared {
		delete(holders, c)
	}
	return nil
}

func (c *advisoryConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	s := c.server
	s.queries.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	id := func(i int) int64 { return args[i].Value.(int64) }
	result := false
	switch query {
	case "SELECT pg_try_advisory_lock_shared($1)":
		if result = s.sharedFree(id(0), c); result {
			c.addShared(id(0))
		}
	case readerGuardedLock:
		if s.sharedFree(id(0), c) && s.sharedFree(id(1), c) {
			result = true
			c.addShared(id(1))
		}
	case "SELECT pg_try_advisory_lock($1)":
		if result = s.exclusiveFree(id(0), c); result {
			s.exclusive[id(0)] = c
		}
	case "SELECT pg_advisory_unlock_shared($1)":
		if holders := s.shared[id(0)]; holders[c] > 0 {
			holders[c]--
			result = true
		}
	case "SELECT pg_advisory_unlock($1)":
		if s.exclusive[id(0)] == c {
			delete(s.exclusive, id(0))
			result = true
		}
	default:
		return nil, fmt.Errorf("unexpected query %q", query)
	}
	return &advisoryRows{value: result}, nil
}

func (c *advisoryConn) addShared(id int64) {
	holders := c.server.shared[id]
	if holders == nil {
		holders = map[*advisoryConn]int{}
		c.server.shared[id] = holders
	}
	holders[c]++
}

type advisoryRows struct {
	value    bool
	consumed bool
}

func (*advisoryRows) Columns() []string { return []string{"locked"} }
func (*advisoryRows) Close() error      { return nil }
func (r *advisoryRows) Next(values []driver.Value) error {
	if r.consumed {
		return io.EOF
	}
	r.consumed = true
	values[0] = r.value
	return nil
}

func advisoryLocks(t *testing.T, limits LockLimits) (*Locks, *sql.DB) {
	t.Helper()
	limits = limits.normalized()
	pool := sql.OpenDB(advisoryConnector{server: newAdvisoryServer()})
	admission := newLockAdmission(limits)
	configureAdvisoryPool(pool, admission.sessions())
	t.Cleanup(func() { _ = pool.Close() })
	return &Locks{database: pool, admission: admission, sharedWait: limits.SharedWait}, pool
}

func webContext() context.Context {
	ctx, _ := coredatabase.WithRequestFailures(context.Background())
	return ctx
}

type acquired struct {
	release func()
	err     error
	at      time.Time
}

func acquireAsync(locks *Locks, ctx context.Context, key string, exclusive bool) <-chan acquired {
	result := make(chan acquired, 1)
	go func() {
		_, release, err := locks.Acquire(ctx, key, exclusive)
		result <- acquired{release: release, err: err, at: time.Now()}
	}()
	return result
}

func receive(t *testing.T, result <-chan acquired, within time.Duration) acquired {
	t.Helper()
	select {
	case r := <-result:
		return r
	case <-time.After(within):
		t.Fatalf("no result within %s", within)
		return acquired{}
	}
}

func pending(t *testing.T, result <-chan acquired, wait time.Duration) {
	t.Helper()
	select {
	case r := <-result:
		if r.release != nil {
			r.release()
		}
		t.Fatalf("expected the acquisition to wait, got %v", r.err)
	case <-time.After(wait):
	}
}

// A writer waiting for readers to finish holds the key's intent: a new
// reader queues behind it instead of joining the readers (before PERF-F11
// steady shared traffic could starve a transfer), the writer gets the key
// once the existing readers leave, and readers continue after it.
func TestLocksWriterIntentQueuesNewReadersPostgres(t *testing.T) {
	locks, _ := advisoryLocks(t, LockLimits{SharedWait: 150 * time.Millisecond})
	_, reader, err := locks.Acquire(context.Background(), "tenant:1", false)
	if err != nil {
		t.Fatal(err)
	}
	writer := acquireAsync(locks, context.Background(), "tenant:1", true)
	pending(t, writer, 80*time.Millisecond)
	started := time.Now()
	_, _, err = locks.Acquire(webContext(), "tenant:1", false)
	if !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("new web reader behind a waiting writer = %v, want ErrBusy", err)
	}
	if waited := time.Since(started); waited < 140*time.Millisecond || waited > 2*time.Second {
		t.Fatalf("new reader gave up after %s, want about the 150ms shared wait", waited)
	}
	// A background reader waits as long as needed, still behind the writer.
	background := acquireAsync(locks, context.Background(), "tenant:1", false)
	pending(t, background, 50*time.Millisecond)
	reader()
	w := receive(t, writer, 2*time.Second)
	if w.err != nil {
		t.Fatal(w.err)
	}
	pending(t, background, 50*time.Millisecond)
	w.release()
	b := receive(t, background, 2*time.Second)
	if b.err != nil {
		t.Fatal(b.err)
	}
	b.release()
}

// A web reader of a tenant held exclusively waits without a session and
// fails with ErrBusy after the shared wait; meanwhile other tenants are
// served at once, because the waiters do not drain the web budget.
func TestLocksWebReadersOfAnExclusiveTenantDoNotDrainTheBudget(t *testing.T) {
	locks, pool := advisoryLocks(t, LockLimits{Connections: 2, Background: 1, Wait: 100 * time.Millisecond, SharedWait: 300 * time.Millisecond})
	_, moving, err := locks.Acquire(context.Background(), "tenant:moving", true)
	if err != nil {
		t.Fatal(err)
	}
	defer moving()
	var waiters []<-chan acquired
	for range 8 {
		waiters = append(waiters, acquireAsync(locks, webContext(), "tenant:moving", false))
	}
	time.Sleep(60 * time.Millisecond)
	for i := range 5 {
		_, release, err := locks.Acquire(webContext(), fmt.Sprintf("tenant:%d", i), false)
		if err != nil {
			t.Fatalf("another tenant while %d requests wait for a moving one: %v", len(waiters), err)
		}
		release()
	}
	// Waiting readers hold no session: each poll borrows one for a single
	// try and returns it, so a snapshot can catch a poll in flight. Sessions
	// held by waiters would keep the count above the writer's at every
	// sample; polls in flight never exceed the budget.
	quiet, peak := false, 0
	for deadline := time.Now().Add(250 * time.Millisecond); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		inUse := pool.Stats().InUse
		peak = max(peak, inUse)
		if inUse <= 1 {
			quiet = true
			break
		}
	}
	if !quiet || peak > 2 {
		t.Fatalf("lock sessions while readers wait: never only the writer's (peak %d, budget 2)", peak)
	}
	for _, waiter := range waiters {
		r := receive(t, waiter, 3*time.Second)
		if !errors.Is(r.err, domain.ErrBusy) {
			t.Fatalf("waiter = %v, want ErrBusy", r.err)
		}
	}
}

// Background work has its own budget: a full background budget cannot
// make web requests wait, and the reverse.
func TestLocksBackgroundBudgetIsSeparate(t *testing.T) {
	locks, _ := advisoryLocks(t, LockLimits{Connections: 1, Background: 1, Wait: 80 * time.Millisecond})
	_, job, err := locks.Acquire(context.Background(), "tenant:1", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := locks.Acquire(context.Background(), "tenant:2", false); !errors.Is(err, domain.ErrLockCapacity) {
		t.Fatalf("second job = %v, want ErrLockCapacity", err)
	}
	_, web, err := locks.Acquire(webContext(), "tenant:3", false)
	if err != nil {
		t.Fatalf("web request while the background budget is full: %v", err)
	}
	if _, _, err := locks.Acquire(webContext(), "tenant:4", false); !errors.Is(err, domain.ErrLockCapacity) {
		t.Fatalf("second web request = %v, want ErrLockCapacity", err)
	}
	job()
	_, again, err := locks.Acquire(context.Background(), "tenant:2", false)
	if err != nil {
		t.Fatalf("job after the background slot was freed: %v", err)
	}
	again()
	web()
}

// Writers queue behind each other; a writer that gives up returns its
// intent, so readers continue.
func TestLocksCancelledWriterReleasesItsIntent(t *testing.T) {
	locks, pool := advisoryLocks(t, LockLimits{SharedWait: 100 * time.Millisecond})
	_, reader, err := locks.Acquire(context.Background(), "tenant:1", false)
	if err != nil {
		t.Fatal(err)
	}
	defer reader()
	ctx, cancel := context.WithCancel(context.Background())
	writer := acquireAsync(locks, ctx, "tenant:1", true)
	pending(t, writer, 60*time.Millisecond)
	cancel()
	if r := receive(t, writer, 2*time.Second); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled writer = %v", r.err)
	}
	_, next, err := locks.Acquire(webContext(), "tenant:1", false)
	if err != nil {
		t.Fatalf("reader after a cancelled writer: %v", err)
	}
	next()
	if inUse := pool.Stats().InUse; inUse != 1 {
		t.Fatalf("%d sessions in use, want only the first reader's", inUse)
	}
}

// Many readers and writers on a few keys under -race: every acquisition
// either succeeds or fails with ErrBusy, a writer is never alone with a
// reader, and every session and slot comes back.
func TestLocksMixedTrafficKeepsExclusion(t *testing.T) {
	locks, pool := advisoryLocks(t, LockLimits{Connections: 4, Background: 3, Wait: 5 * time.Second, SharedWait: 2 * time.Second})
	var state [3]struct {
		mu       sync.Mutex
		readers  int
		writing  bool
		violated bool
	}
	var wg sync.WaitGroup
	for g := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 15 {
				k := (g + i) % len(state)
				exclusive := (g+i)%6 == 0
				ctx := context.Background()
				if g%2 == 0 {
					ctx = webContext()
				}
				_, release, err := locks.Acquire(ctx, fmt.Sprintf("tenant:%d", k), exclusive)
				if errors.Is(err, domain.ErrBusy) && !exclusive {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				s := &state[k]
				s.mu.Lock()
				if s.writing || (exclusive && s.readers > 0) {
					s.violated = true
				}
				if exclusive {
					s.writing = true
				} else {
					s.readers++
				}
				s.mu.Unlock()
				time.Sleep(time.Millisecond)
				s.mu.Lock()
				if exclusive {
					s.writing = false
				} else {
					s.readers--
				}
				s.mu.Unlock()
				release()
			}
		}()
	}
	wg.Wait()
	for k := range state {
		if state[k].violated {
			t.Fatalf("key %d: a writer overlapped another holder", k)
		}
	}
	if inUse := pool.Stats().InUse; inUse != 0 {
		t.Fatalf("%d sessions still in use", inUse)
	}
	if len(locks.admission.web) != 0 || len(locks.admission.background) != 0 {
		t.Fatal("budget slots not returned")
	}
}

// SQLite flock path: the same writer intent and bounded web wait, across two
// Locks instances (two processes sharing the lock directory).
func TestLocksWriterIntentQueuesNewReadersSQLite(t *testing.T) {
	directory := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "landlord.sqlite")
	first := sqliteLocks(t, directory, databasePath)
	second := sqliteLocks(t, directory, databasePath)
	first.sharedWait, second.sharedWait = 150*time.Millisecond, 150*time.Millisecond
	_, reader, err := first.Acquire(context.Background(), "tenant:1", false)
	if err != nil {
		t.Fatal(err)
	}
	writer := acquireAsync(second, context.Background(), "tenant:1", true)
	pending(t, writer, 80*time.Millisecond)
	started := time.Now()
	if _, _, err := first.Acquire(webContext(), "tenant:1", false); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("new web reader behind a waiting writer = %v, want ErrBusy", err)
	}
	if waited := time.Since(started); waited < 140*time.Millisecond {
		t.Fatalf("gave up after %s, before the shared wait", waited)
	}
	reader()
	w := receive(t, writer, 2*time.Second)
	if w.err != nil {
		t.Fatal(w.err)
	}
	// Held exclusively: a web reader fails with ErrBusy, a nested-free other
	// key is unaffected.
	if _, _, err := first.Acquire(webContext(), "tenant:1", false); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("web reader of an exclusive key = %v, want ErrBusy", err)
	}
	mustLock(t, first, "tenant:2", false)()
	w.release()
	mustLock(t, first, "tenant:1", false)()
}
