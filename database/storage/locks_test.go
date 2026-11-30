package storage

import (
	"bufio"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/orm"
)

type lockTestORM struct {
	orm.Orm
	config database.Config
	pool   *sql.DB
}

func (o lockTestORM) Config() database.Config { return o.config }
func (o lockTestORM) DB() (*sql.DB, error)    { return o.pool, nil }

func sqliteLocks(t *testing.T, directory, databasePath string) *Locks {
	t.Helper()
	locks, err := NewLocks(lockTestORM{config: database.Config{Driver: "SQLite", Database: databasePath}}, directory, LockLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return locks
}

func mustLock(t *testing.T, locks *Locks, key string, exclusive bool) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, release, err := locks.Acquire(ctx, key, exclusive)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return release
}

func expectLockBlocked(t *testing.T, locks *Locks, key string, exclusive bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, release, err := locks.Acquire(ctx, key, exclusive)
	if release != nil {
		release()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected blocked lock to expire, got %v", err)
	}
}

func TestLocksSharedCallbacksBlockTransferUntilAllFinish(t *testing.T) {
	directory := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "landlord.sqlite")
	first := sqliteLocks(t, directory, databasePath)
	second := sqliteLocks(t, directory, databasePath)
	readerOne := mustLock(t, first, "tenant-a", false)
	readerTwo := mustLock(t, second, "tenant-a", false)
	// The acquisition context has ended; callbacks still own their locks.
	expectLockBlocked(t, second, "tenant-a", true)
	readerOne()
	expectLockBlocked(t, second, "tenant-a", true)
	readerTwo()
	writer := mustLock(t, second, "tenant-a", true)
	expectLockBlocked(t, first, "tenant-a", false)
	unrelated := mustLock(t, first, "tenant-b", true)
	unrelated()
	writer()
	writer() // Cleanup and callers may both release safely.
	mustLock(t, first, "tenant-a", false)()
}

func TestLocksNamespaceByLandlordAndHashUntrustedKeys(t *testing.T) {
	directory := t.TempDir()
	databases := t.TempDir()
	first := sqliteLocks(t, directory, filepath.Join(databases, "first.sqlite"))
	second := sqliteLocks(t, directory, filepath.Join(databases, "second.sqlite"))
	key := "../../tenant/a/../../../outside"
	mustLock(t, first, key, true)
	mustLock(t, second, key, true)
	files, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected two namespaced lock files, got %d", len(files))
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		if len(file.Name()) != 69 || !strings.HasSuffix(file.Name(), ".lock") || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
			t.Fatalf("insecure lock file: %s, mode %v", file.Name(), info.Mode())
		}
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0700) {
		t.Fatalf("insecure lock directory: %v, %v", info, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := first.Acquire(ctx, "free", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquisition: %v", err)
	}
}

func TestLocksCoordinateSeparateProcesses(t *testing.T) {
	directory := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "landlord.sqlite")
	command := exec.Command(os.Args[0], "-test.run=^TestLocksProcessHelper$")
	command.Env = append(os.Environ(), "TENANCY_LOCK_HELPER=1", "TENANCY_LOCK_DIRECTORY="+directory, "TENANCY_LOCK_DATABASE="+databasePath)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = command.Process.Kill() })
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(output).ReadString('\n')
		ready <- line
	}()
	select {
	case line := <-ready:
		if line != "locked\n" {
			t.Fatalf("child did not acquire lock: %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for child lock")
	}
	locks := sqliteLocks(t, directory, databasePath)
	expectLockBlocked(t, locks, "tenant-a", true)
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	mustLock(t, locks, "tenant-a", true)()
}

func TestLocksProcessHelper(t *testing.T) {
	if os.Getenv("TENANCY_LOCK_HELPER") != "1" {
		return
	}
	locks := sqliteLocks(t, os.Getenv("TENANCY_LOCK_DIRECTORY"), os.Getenv("TENANCY_LOCK_DATABASE"))
	release := mustLock(t, locks, "tenant-a", false)
	if _, err := os.Stdout.WriteString("locked\n"); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	release()
}

// A tiny SQL driver verifies connection ownership and error cleanup without
// depending on a running PostgreSQL server or booting application resources.
type lockSQLState struct {
	mu          sync.Mutex
	queries     []string
	closed      int
	failAcquire bool
	failUnlock  bool
}

type lockConnector struct{ state *lockSQLState }
type lockSQLDriver struct{}
type lockSQLConnection struct{ state *lockSQLState }
type lockSQLRows struct{ consumed bool }

func (c lockConnector) Connect(context.Context) (driver.Conn, error) {
	return &lockSQLConnection{state: c.state}, nil
}
func (lockConnector) Driver() driver.Driver { return lockSQLDriver{} }
func (lockSQLDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use connector")
}
func (*lockSQLConnection) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("not implemented")
}
func (*lockSQLConnection) Begin() (driver.Tx, error) {
	return nil, errors.New("not implemented")
}
func (c *lockSQLConnection) Close() error {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.closed++
	return nil
}
func (c *lockSQLConnection) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.queries = append(c.state.queries, query)
	if (strings.Contains(query, "try_advisory") && c.state.failAcquire) ||
		(strings.Contains(query, "advisory_unlock") && c.state.failUnlock) {
		return nil, errors.New("simulated query failure")
	}
	return &lockSQLRows{}, nil
}
func (*lockSQLRows) Columns() []string { return []string{"locked"} }
func (*lockSQLRows) Close() error      { return nil }
func (r *lockSQLRows) Next(values []driver.Value) error {
	if r.consumed {
		return io.EOF
	}
	r.consumed = true
	values[0] = true
	return nil
}

func TestLocksPostgresReleaseAndDiscardUnsafeSessions(t *testing.T) {
	for _, test := range []struct {
		name        string
		exclusive   bool
		failAcquire bool
		failUnlock  bool
	}{
		{name: "shared"},
		{name: "exclusive", exclusive: true},
		{name: "acquisition failure", failAcquire: true},
		{name: "unlock failure", failUnlock: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := &lockSQLState{failAcquire: test.failAcquire, failUnlock: test.failUnlock}
			pool := sql.OpenDB(lockConnector{state: state})
			t.Cleanup(func() { _ = pool.Close() })
			// Exercise advisory SQL/session cleanup directly with this SQL fake.
			// NewLocks clones the real native pgx configuration for production.
			locks := &Locks{database: pool}
			ctx, cancel := context.WithCancel(context.Background())
			_, release, err := locks.Acquire(ctx, "tenant-a", test.exclusive)
			cancel()
			if test.failAcquire {
				if err == nil {
					t.Fatal("expected acquisition failure")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if pool.Stats().InUse != 1 {
					t.Fatal("lock did not retain its dedicated connection")
				}
				release()
				release()
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			if test.failAcquire || test.failUnlock {
				if state.closed != 1 || pool.Stats().Idle != 0 {
					t.Fatal("unsafe PostgreSQL session returned to pool")
				}
			} else {
				if state.closed != 0 || pool.Stats().Idle != 1 {
					t.Fatal("successful release closed shared database pool")
				}
				unlock := "SELECT pg_advisory_unlock_shared($1)"
				if test.exclusive {
					unlock = "SELECT pg_advisory_unlock($1)"
				}
				if len(state.queries) != 2 || state.queries[1] != unlock {
					t.Fatalf("incorrect or repeated unlock: %v", state.queries)
				}
			}
		})
	}
}

func TestLocksPostgresRejectsUnsupportedNativeDriverWithoutLeakingLease(t *testing.T) {
	pool := sql.OpenDB(lockConnector{state: &lockSQLState{}})
	t.Cleanup(func() { _ = pool.Close(); postgresAdvisoryPools.Delete(pool) })
	locks, err := NewLocks(lockTestORM{config: database.Config{Driver: "PostgreSQL"}, pool: pool}, "", LockLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := locks.Acquire(context.Background(), "tenant-a", false); err == nil || !strings.Contains(err.Error(), "native pgx driver") {
		t.Fatalf("unsupported driver was not rejected: %v", err)
	}
	if pool.Stats().InUse != 0 {
		t.Fatal("landlord initialization lease leaked")
	}
}

func TestLocksPostgresPoolDoesNotStarveLandlord(t *testing.T) {
	dsn := os.Getenv("TENANCY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL DSN not supplied")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	landlord := lockTestORM{config: database.Config{Driver: "PostgreSQL"}, pool: pool}
	first, err := NewLocks(landlord, "", LockLimits{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewLocks(landlord, "", LockLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if first.advisory != second.advisory {
		t.Fatal("lock instances do not share their dedicated advisory pool")
	}
	t.Cleanup(func() {
		if first.advisory.pool != nil {
			_ = first.advisory.pool.Close()
		}
		postgresAdvisoryPools.Delete(pool)
	})
	readerOne := mustLock(t, first, "pool-starvation-test", false)
	readerTwo := mustLock(t, second, "pool-starvation-test", false)
	if pool.Stats().InUse != 0 || first.advisory.pool == pool {
		t.Fatal("held advisory locks occupy the landlord query pool")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var value int
	if err := pool.QueryRowContext(ctx, "SELECT 1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("landlord query starved while tenant locks held: %v", err)
	}
	expectLockBlocked(t, second, "pool-starvation-test", true)
	readerOne()
	readerTwo()
	mustLock(t, second, "pool-starvation-test", true)()
}
