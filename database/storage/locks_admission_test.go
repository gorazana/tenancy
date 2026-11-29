package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"

	"github.com/gorazana/tenancy/domain"
)

// PERF-004: bounded admission of PostgreSQL advisory-lock sessions. These
// tests use the SQL fake (every try-lock succeeds) for the admission and
// ownership rules; the PostgreSQL variants below use a real server.

func boundedFakeLocks(t *testing.T, connections int, wait time.Duration) (*Locks, *sql.DB) {
	t.Helper()
	pool := sql.OpenDB(lockConnector{state: &lockSQLState{}})
	pool.SetMaxOpenConns(connections)
	t.Cleanup(func() { _ = pool.Close() })
	// These tests use background contexts; both budgets get the same size.
	return &Locks{database: pool, admission: newLockAdmission(LockLimits{Connections: connections, Background: connections, Wait: wait})}, pool
}

func TestLockLimitsDefaultsAndConfiguration(t *testing.T) {
	// PERF-F1 lowered the default budget from 50 to 20.
	if DefaultLockConnections != 20 {
		t.Fatalf("DefaultLockConnections = %d, want 20", DefaultLockConnections)
	}
	if limits := LockLimitsFrom(&testConfig{values: map[string]any{}}); limits != (LockLimits{Connections: 20, Background: 5, Wait: 10 * time.Second, SharedWait: 3 * time.Second}) {
		t.Fatalf("configured defaults = %+v", limits)
	}
	// An explicit budget in an existing installation is still honoured.
	if limits := LockLimitsFrom(&testConfig{values: map[string]any{"tenancy.lock_connections": 50}}); limits.Connections != 50 {
		t.Fatalf("explicit budget = %+v, want 50", limits)
	}
	// PERF-F11: background budget and shared wait are configurable.
	if limits := LockLimitsFrom(&testConfig{values: map[string]any{"tenancy.lock_background_connections": 2, "tenancy.lock_shared_wait_seconds": 7}}); limits.Background != 2 || limits.SharedWait != 7*time.Second {
		t.Fatalf("explicit background budget and shared wait = %+v", limits)
	}
	limits := LockLimits{}.normalized()
	if limits.Connections != DefaultLockConnections || limits.Wait != DefaultLockWait || limits.Background != DefaultLockBackgroundConnections || limits.SharedWait != DefaultLockSharedWait {
		t.Fatalf("defaults = %+v", limits)
	}
	limits = LockLimits{Connections: 3, Wait: time.Second}.normalized()
	if limits.Connections != 3 || limits.Wait != time.Second {
		t.Fatalf("explicit limits changed: %+v", limits)
	}
}

func TestConfigureAdvisoryPoolKeepsIdleUpToBudget(t *testing.T) {
	recorded := &recordingPool{}
	configureAdvisoryPool(recorded, 7)
	if want := []any{7, 7, 5 * time.Minute, 30 * time.Minute}; fmt.Sprint(recorded.args) != fmt.Sprint(want) || fmt.Sprint(recorded.calls) != "[open idle idletime lifetime]" {
		t.Fatalf("calls = %v %v, want %v", recorded.calls, recorded.args, want)
	}
	// On a real pool, releasing every session keeps them all idle: no churn.
	db := openFileSQLite(t, "advisory")
	configureAdvisoryPool(db, 7)
	ctx := context.Background()
	held := make([]*sql.Conn, 0, 7)
	for range 7 {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	for _, conn := range held {
		_ = conn.Close()
	}
	if stats := db.Stats(); stats.Idle != 7 || stats.MaxIdleClosed != 0 {
		t.Fatalf("released sessions were not kept idle: %+v", stats)
	}
}

// get() itself must size the pool it opens: the budget as both max open and
// max idle, so overlapping holders reuse sessions (PERF-F1).
func TestAdvisoryPoolGetAppliesBudget(t *testing.T) {
	db := openFileSQLite(t, "advisory-get")
	db.SetMaxIdleConns(2) // the pre-PERF-F1 churn setting, which get must replace
	opened := 0
	advisory := &postgresAdvisoryPool{
		initialization: make(chan struct{}, 1),
		admission:      newLockAdmission(LockLimits{Connections: 4, Background: 2, Wait: time.Second}),
		open: func(context.Context) (*sql.DB, error) {
			opened++
			return db, nil
		},
	}
	ctx := context.Background()
	pool, err := advisory.get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := advisory.get(ctx); err != nil || again != pool || opened != 1 {
		t.Fatalf("second get = %p, %v after %d opens; want the same pool opened once", again, err, opened)
	}
	if got := pool.Stats().MaxOpenConnections; got != 6 {
		t.Fatalf("max open = %d, want both budgets 4 + 2", got)
	}
	held := make([]*sql.Conn, 0, 6)
	for range 6 {
		conn, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	for _, conn := range held {
		_ = conn.Close()
	}
	if stats := pool.Stats(); stats.Idle != 6 || stats.MaxIdleClosed != 0 {
		t.Fatalf("get did not keep idle sessions up to the budget: %+v", stats)
	}
}

func TestLocksNestedAcquisitionUnderTinyBudgetDoesNotDeadlock(t *testing.T) {
	locks, pool := boundedFakeLocks(t, 1, 100*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	owned, outer, err := locks.Acquire(ctx, "tenant:7", true)
	if err != nil {
		t.Fatal(err)
	}
	// Nested locks (tenant -> migration bootstrap -> migration) reuse the
	// owner's only session instead of waiting for the exhausted budget.
	nestedCtx, bootstrap, err := locks.Acquire(owned, "migration:identity-bootstrap", true)
	if err != nil {
		t.Fatalf("nested lock waited for capacity: %v", err)
	}
	_, migration, err := locks.Acquire(nestedCtx, "migration:identity", true)
	if err != nil {
		t.Fatalf("doubly nested lock waited for capacity: %v", err)
	}
	if open := pool.Stats().OpenConnections; open != 1 {
		t.Fatalf("nested locks opened %d sessions, want 1", open)
	}
	// A new outermost holder cannot pass the budget and fails clearly.
	started := time.Now()
	if _, _, err := locks.Acquire(context.Background(), "tenant:8", false); !errors.Is(err, domain.ErrLockCapacity) {
		t.Fatalf("over-budget acquisition = %v, want ErrLockCapacity", err)
	}
	if waited := time.Since(started); waited < 90*time.Millisecond {
		t.Fatalf("capacity error after %s, before the configured wait", waited)
	}
	// Releasing the outer lock first keeps the session (and its slot) until
	// the nested holds are released too.
	outer()
	if _, _, err := locks.Acquire(context.Background(), "tenant:8", false); !errors.Is(err, domain.ErrLockCapacity) {
		t.Fatalf("slot freed while nested locks still held: %v", err)
	}
	migration()
	bootstrap()
	bootstrap()
	_, next, err := locks.Acquire(ctx, "tenant:8", false)
	if err != nil {
		t.Fatalf("slot not returned after the last release: %v", err)
	}
	next()
	// A context whose owner has released everything starts a new owner.
	_, again, err := locks.Acquire(owned, "tenant:9", false)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestLocksAdmissionWaitRespectsCancellationAndQueues(t *testing.T) {
	locks, _ := boundedFakeLocks(t, 1, time.Minute)
	_, held, err := locks.Acquire(context.Background(), "tenant:1", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, release, err := locks.Acquire(ctx, "tenant:2", false)
		if release != nil {
			release()
		}
		result <- err
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled admission wait = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("admission wait ignored cancellation")
	}
	// A waiter is admitted as soon as the holder releases.
	go func() {
		_, release, err := locks.Acquire(context.Background(), "tenant:3", false)
		if release != nil {
			release()
		}
		result <- err
	}()
	time.Sleep(50 * time.Millisecond)
	held()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter not admitted after release")
	}
}

func TestLocksOwnerSessionKeepsSharedAndExclusiveRules(t *testing.T) {
	locks, _ := boundedFakeLocks(t, 1, time.Second)
	owned, release, err := locks.Acquire(context.Background(), "tenant:7", false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// PostgreSQL never makes a session conflict with itself; the owner's
	// session enforces the rules between its own holds in process.
	_, shared, err := locks.Acquire(owned, "tenant:7", false)
	if err != nil {
		t.Fatalf("nested shared lock refused: %v", err)
	}
	// An exclusive request through the owner's own chain could only wait on
	// the owner's shared hold: it fails at once instead (PERF-004 review).
	started := time.Now()
	if _, _, err := locks.Acquire(owned, "tenant:7", true); !errors.Is(err, domain.ErrLockUpgrade) || time.Since(started) > 50*time.Millisecond {
		t.Fatalf("exclusive request over the owner's shared hold: %v after %v", err, time.Since(started))
	}
	shared()
	_, exclusive, err := locks.Acquire(owned, "migration:x", true)
	if err != nil {
		t.Fatal(err)
	}
	// A concurrent caller sharing the owner's context still waits for it.
	done := make(chan error, 1)
	go func() {
		_, again, err := locks.Acquire(owned, "migration:x", true)
		if again != nil {
			again()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("second exclusive hold granted in the same session: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	exclusive()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// PERF-004 review: a request through a chain that already holds the key
// exclusively, or an exclusive request over a key it holds shared, fails fast
// with ErrLockUpgrade on both backends and leaves the holds intact.
func TestLocksNestedUpgradeFailsFast(t *testing.T) {
	fileLocks := &Locks{directory: t.TempDir(), namespace: "synthetic"}
	postgresLocks, _ := boundedFakeLocks(t, 1, time.Second)
	for name, locks := range map[string]*Locks{"file": fileLocks, "session": postgresLocks} {
		for _, rootExclusive := range []bool{false, true} {
			owned, release, err := locks.Acquire(context.Background(), "tenant:9", rootExclusive)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			nested, nestedRelease, err := locks.Acquire(owned, "migration:9", false)
			if err != nil {
				t.Fatalf("%s: unrelated nested key refused: %v", name, err)
			}
			for _, exclusive := range []bool{true, false} {
				if !rootExclusive && !exclusive {
					continue // shared under shared is allowed
				}
				started := time.Now()
				if _, _, err := locks.Acquire(nested, "tenant:9", exclusive); !errors.Is(err, domain.ErrLockUpgrade) || time.Since(started) > 50*time.Millisecond {
					t.Fatalf("%s root exclusive=%v nested exclusive=%v: %v after %v", name, rootExclusive, exclusive, err, time.Since(started))
				}
			}
			if !rootExclusive {
				_, again, err := locks.Acquire(nested, "tenant:9", false)
				if err != nil {
					t.Fatalf("%s: nested shared refused: %v", name, err)
				}
				again()
			}
			nestedRelease()
			release()
			// After release the key is free again for a fresh caller.
			_, fresh, err := locks.Acquire(context.Background(), "tenant:9", true)
			if err != nil {
				t.Fatalf("%s: key not released: %v", name, err)
			}
			fresh()
		}
	}
}

func TestLocksBrokenOwnerSessionIsDiscardedAfterLastRelease(t *testing.T) {
	state := &lockSQLState{}
	pool := sql.OpenDB(lockConnector{state: state})
	t.Cleanup(func() { _ = pool.Close() })
	locks := &Locks{database: pool, admission: newLockAdmission(LockLimits{Connections: 1, Wait: time.Second})}
	owned, outer, err := locks.Acquire(context.Background(), "tenant:7", true)
	if err != nil {
		t.Fatal(err)
	}
	state.mu.Lock()
	state.failAcquire = true
	state.mu.Unlock()
	if _, _, err := locks.Acquire(owned, "migration:x", true); err == nil {
		t.Fatal("expected nested acquisition failure")
	}
	if _, _, err := locks.Acquire(owned, "migration:y", true); err == nil {
		t.Fatal("nested acquisition reused a session in an unknown lock state")
	}
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed != 0 {
		t.Fatal("session discarded while the owner still holds its lock")
	}
	outer()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed != 1 || pool.Stats().Idle != 0 {
		t.Fatal("session in an unknown lock state returned to the pool")
	}
}

// postgresLockLandlord opens a landlord pool for a disposable PostgreSQL DSN,
// tagged with an application name so its advisory sessions can be counted.
func postgresLockLandlord(t *testing.T, application string) (*sql.DB, lockTestORM) {
	t.Helper()
	dsn := os.Getenv("TENANCY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL DSN not supplied")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Scheme == "" {
		t.Skip("PostgreSQL DSN must be a URL to tag lock sessions")
	}
	query := parsed.Query()
	query.Set("application_name", application)
	parsed.RawQuery = query.Encode()
	pool, err := sql.Open("pgx", parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	return pool, lockTestORM{config: database.Config{Driver: "PostgreSQL"}, pool: pool}
}

func closeAdvisory(t *testing.T, landlord *sql.DB, locks *Locks) {
	t.Cleanup(func() {
		if locks.advisory.pool != nil {
			_ = locks.advisory.pool.Close()
		}
		postgresAdvisoryPools.Delete(landlord)
	})
}

func TestLocksPostgresBoundedAdmissionUnderConcurrentTenants(t *testing.T) {
	application := fmt.Sprintf("perf004-%d", time.Now().UnixNano())
	landlord, orm := postgresLockLandlord(t, application)
	const budget = 3
	locks, err := NewLocks(orm, "", LockLimits{Connections: budget, Background: budget, Wait: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	closeAdvisory(t, landlord, locks)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var peak, holders, maxHolders atomic.Int64
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			var sessions int64
			// The landlord pool (one connection, running this query) shares the tag.
			if err := landlord.QueryRowContext(ctx, "SELECT count(*) - 1 FROM pg_stat_activity WHERE application_name = $1", application).Scan(&sessions); err == nil && sessions > peak.Load() {
				peak.Store(sessions)
			}
		}
	}()
	var wg sync.WaitGroup
	errs := make(chan error, 24)
	for tenant := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			owned, release, err := locks.Acquire(ctx, fmt.Sprintf("tenant:%d", tenant), tenant%4 == 0)
			if err != nil {
				errs <- err
				return
			}
			defer release()
			if n := holders.Add(1); n > maxHolders.Load() {
				maxHolders.Store(n)
			}
			defer holders.Add(-1)
			// Every tenant nests a contended exclusive lock (like the tenant
			// migration lock). With a naive pool cap of 3 this deadlocks.
			nested, migration, err := locks.Acquire(owned, "migration:shared-identity", true)
			if err != nil {
				errs <- err
				return
			}
			_, bootstrap, err := locks.Acquire(nested, "migration:identity-bootstrap", true)
			if err != nil {
				migration()
				errs <- err
				return
			}
			time.Sleep(5 * time.Millisecond)
			bootstrap()
			migration()
		}()
	}
	wg.Wait()
	close(stop)
	<-sampled
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent tenant lock failed: %v", err)
	}
	if maxHolders.Load() > budget {
		t.Fatalf("%d outermost holders exceeded the budget %d", maxHolders.Load(), budget)
	}
	if peak.Load() > budget || peak.Load() == 0 {
		t.Fatalf("peak advisory sessions = %d, budget %d", peak.Load(), budget)
	}
	if open := locks.advisory.pool.Stats().OpenConnections; open > budget {
		t.Fatalf("advisory pool holds %d connections over budget %d", open, budget)
	}
}

func TestLocksPostgresNestedLockWaitsForOtherProcessThenAcquires(t *testing.T) {
	application := fmt.Sprintf("perf004-x-%d", time.Now().UnixNano())
	firstLandlord, firstORM := postgresLockLandlord(t, application)
	secondLandlord, secondORM := postgresLockLandlord(t, application)
	// Two landlord pools model two processes, each with a budget of one.
	first, err := NewLocks(firstORM, "", LockLimits{Connections: 1, Background: 1, Wait: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	closeAdvisory(t, firstLandlord, first)
	second, err := NewLocks(secondORM, "", LockLimits{Connections: 1, Background: 1, Wait: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	closeAdvisory(t, secondLandlord, second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, other, err := second.Acquire(ctx, "perf004:migration", true)
	if err != nil {
		t.Fatal(err)
	}
	owned, outer, err := first.Acquire(ctx, "perf004:tenant", true)
	if err != nil {
		t.Fatal(err)
	}
	defer outer()
	acquired := make(chan error, 1)
	go func() {
		_, nested, err := first.Acquire(owned, "perf004:migration", true)
		if nested != nil {
			nested()
		}
		acquired <- err
	}()
	select {
	case err := <-acquired:
		t.Fatalf("nested lock ignored the other session's exclusive hold: %v", err)
	case <-time.After(300 * time.Millisecond):
		// Longer than the admission wait: a nested lock never asks for capacity.
	}
	other()
	if err := <-acquired; err != nil {
		t.Fatalf("nested lock not acquired after the other process released: %v", err)
	}
	// The other process's own budget is free again; its new owner is admitted.
	_, again, err := second.Acquire(ctx, "perf004:tenant-2", false)
	if err != nil {
		t.Fatal(err)
	}
	again()
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, _, err := second.Acquire(short, "perf004:tenant", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shared lock over another process's exclusive hold = %v", err)
	}
}
