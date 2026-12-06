package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
)

// PERF-F1: tenant connection pools are narrowed once per name and release
// idle connections without closing the pool.

func TestPoolLimitsFromDefaults(t *testing.T) {
	limits := PoolLimitsFrom(&testConfig{values: map[string]any{}})
	want := PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: 5 * time.Minute, Lifetime: 1800 * time.Second}
	if limits != want {
		t.Fatalf("defaults = %+v, want %+v", limits, want)
	}
	limits = PoolLimitsFrom(&testConfig{values: map[string]any{"database.pool.conn_max_lifetime": 60}})
	if limits.Lifetime != time.Minute {
		t.Fatalf("lifetime = %s, want the global database.pool lifetime", limits.Lifetime)
	}
	limits = PoolLimitsFrom(&testConfig{values: map[string]any{"tenancy.pool.max_open_conns": 8, "tenancy.pool.max_idle_conns": 2, "tenancy.pool.conn_max_idletime": 30}})
	if limits.MaxOpen != 8 || limits.MaxIdle != 2 || limits.IdleTime != 30*time.Second {
		t.Fatalf("configured limits = %+v", limits)
	}
}

func TestPoolLimitsNormalized(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want PoolLimits
	}{
		{"zero open", PoolLimits{MaxOpen: 0, MaxIdle: 1, IdleTime: time.Minute}, PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: time.Minute}},
		{"negative open", PoolLimits{MaxOpen: -1, MaxIdle: 1, IdleTime: time.Minute}, PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: time.Minute}},
		{"negative idle", PoolLimits{MaxOpen: 4, MaxIdle: -1, IdleTime: time.Minute}, PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: time.Minute}},
		{"idle above open", PoolLimits{MaxOpen: 4, MaxIdle: 9, IdleTime: time.Minute}, PoolLimits{MaxOpen: 4, MaxIdle: 4, IdleTime: time.Minute}},
		{"zero idle kept", PoolLimits{MaxOpen: 4, MaxIdle: 0, IdleTime: time.Minute}, PoolLimits{MaxOpen: 4, MaxIdle: 0, IdleTime: time.Minute}},
		{"zero idle time", PoolLimits{MaxOpen: 4, MaxIdle: 1}, PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: 5 * time.Minute}},
		{"negative lifetime", PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: time.Minute, Lifetime: -1}, PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: time.Minute}},
		{"explicit", PoolLimits{MaxOpen: 10, MaxIdle: 3, IdleTime: time.Hour, Lifetime: time.Hour}, PoolLimits{MaxOpen: 10, MaxIdle: 3, IdleTime: time.Hour, Lifetime: time.Hour}},
	} {
		if got := tc.in.normalized(); got != tc.want {
			t.Errorf("%s: %+v.normalized() = %+v, want %+v", tc.name, tc.in, got, tc.want)
		}
	}
}

type recordingPool struct {
	mu    sync.Mutex
	calls []string
	args  []any
}

func (r *recordingPool) record(name string, value any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
	r.args = append(r.args, value)
}
func (r *recordingPool) SetMaxOpenConns(n int)              { r.record("open", n) }
func (r *recordingPool) SetMaxIdleConns(n int)              { r.record("idle", n) }
func (r *recordingPool) SetConnMaxIdleTime(d time.Duration) { r.record("idletime", d) }
func (r *recordingPool) SetConnMaxLifetime(d time.Duration) { r.record("lifetime", d) }

func TestPoolLimitsApplyOrder(t *testing.T) {
	pool := &recordingPool{}
	PoolLimits{MaxOpen: 4, MaxIdle: 1, IdleTime: 5 * time.Minute, Lifetime: time.Hour}.apply(pool)
	if want := []string{"open", "idle", "idletime", "lifetime"}; !reflect.DeepEqual(pool.calls, want) {
		t.Fatalf("calls = %v, want %v", pool.calls, want)
	}
	if want := []any{4, 1, 5 * time.Minute, time.Hour}; !reflect.DeepEqual(pool.args, want) {
		t.Fatalf("values = %v, want %v", pool.args, want)
	}
}

func openFileSQLite(t *testing.T, name string) *sql.DB {
	t.Helper()
	pool, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), name+".sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func TestPoolLimitsReleaseIdleWithoutClose(t *testing.T) {
	db := openFileSQLite(t, "idle")
	PoolLimits{MaxOpen: 2, MaxIdle: 1, IdleTime: time.Second}.apply(db)
	if got := db.Stats().MaxOpenConnections; got != 2 {
		t.Fatalf("max open = %d, want 2", got)
	}
	ctx := context.Background()
	first, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	_ = second.Close()
	if idle := db.Stats().Idle; idle > 1 {
		t.Fatalf("idle = %d, want at most 1", idle)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		stats := db.Stats()
		if stats.OpenConnections == 0 && stats.MaxIdleTimeClosed >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("idle connections were not released: %+v", stats)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The pool itself stays usable: Goravel keeps handing out this handle.
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("pool unusable after idle release: %v", err)
	}
}

func poolManager(t *testing.T, shared string, names ...string) (*Manager, map[string]*sql.DB) {
	t.Helper()
	connections := map[string]*testORM{}
	pools := map[string]*sql.DB{}
	values := map[string]any{"database.default": "default", "tenancy.shared_connection": shared, "tenancy.lock_directory": filepath.Join(t.TempDir(), "locks")}
	for _, name := range names {
		pool := openFileSQLite(t, name)
		pool.SetMaxOpenConns(20)
		pools[name] = pool
		connections[name] = &testORM{pool: pool, configuration: database.Config{Driver: "SQLite"}, connections: connections}
		values["database.connections."+name] = true
	}
	root := connections["default"]
	manager, err := NewManager(root, &testSchema{orm: root}, &testConfig{values: values}, fixtureRegistry(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	return manager, pools
}

func TestConnectionNarrowsOnlyTenantPools(t *testing.T) {
	manager, pools := poolManager(t, "default", "default", "tdb_x", "backup_verify_x", "tsrv_x")
	for name := range pools {
		if _, err := manager.connection(name); err != nil {
			t.Fatal(err)
		}
	}
	for name, pool := range pools {
		want := 4
		if name == "default" {
			want = 20
		}
		if got := pool.Stats().MaxOpenConnections; got != want {
			t.Errorf("%s max open = %d, want %d", name, got, want)
		}
	}

	// A shared connection other than database.default: both keep the global
	// limits, every other name is still narrowed.
	manager, pools = poolManager(t, "shared", "default", "shared", "tdb_y")
	for name := range pools {
		if _, err := manager.connection(name); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]int{"default": 20, "shared": 20, "tdb_y": 4} {
		if got := pools[name].Stats().MaxOpenConnections; got != want {
			t.Errorf("%s max open = %d, want %d", name, got, want)
		}
	}
}

func TestConnectionTunesExactlyOnce(t *testing.T) {
	manager, pools := poolManager(t, "default", "default", "tdb_x")
	var tuned atomic.Int32
	manager.tune = func(name string, _ poolSetter) {
		if name == "tdb_x" {
			tuned.Add(1)
		}
	}
	var wg sync.WaitGroup
	results := make([]*sql.DB, 64)
	errs := make([]error, 64)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := manager.connection("tdb_x")
			results[i], errs[i] = c.pool, err
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if results[i] != pools["tdb_x"] {
			t.Fatalf("call %d returned a different pool", i)
		}
	}
	if got := tuned.Load(); got != 1 {
		t.Fatalf("tdb_x tuned %d times, want 1", got)
	}
}
