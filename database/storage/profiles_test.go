package storage

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	frameworkconfig "github.com/goravel/framework/config"
	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/orm"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/tenancy/domain"
)

// goravelConfig is the framework's real configuration (viper), so the race
// detector sees the same map writes and reads production does (PA-03).
func goravelConfig(t *testing.T) config.Config {
	t.Helper()
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	return frameworkconfig.NewApplication(filepath.Join(t.TempDir(), "missing.env"))
}

// countingConfig counts writes of isolated tenant profiles.
type countingConfig struct {
	config.Config
	mu   sync.Mutex
	adds map[string]int
}

func (c *countingConfig) Add(name string, value any) {
	if strings.HasPrefix(name, "database.connections.tdb_") {
		c.mu.Lock()
		c.adds[strings.TrimPrefix(name, "database.connections.")]++
		c.mu.Unlock()
	}
	c.Config.Add(name, value)
}

// profileORM resolves named connections the way Goravel v1.18 does on a
// cache miss: gorm.BuildQuery reads database.connections.<name>.via and the
// SQLite driver reads the profile's database from the same configuration.
type profileORM struct {
	*testORM
	config config.Config
	mu     sync.Mutex
	built  map[string]*testORM
}

func (o *profileORM) Connection(name string) orm.Orm {
	o.mu.Lock()
	defer o.mu.Unlock()
	if built, ok := o.built[name]; ok {
		return built
	}
	if _, ok := o.config.Get("database.connections." + name + ".via").(func() (driver.Driver, error)); !ok {
		return nil
	}
	location := o.config.GetString("database.connections." + name + ".database")
	pool, err := sql.Open("sqlite3", "file:"+location)
	if err != nil {
		return nil
	}
	built := &testORM{pool: pool, configuration: database.Config{Driver: "SQLite", Database: location}}
	o.built[name] = built
	return built
}

func (o *profileORM) close() {
	for _, built := range o.built {
		built.pool.Close()
	}
}

type profileFixture struct {
	manager     *Manager
	provisioner *Provisioner
	config      *countingConfig
}

func newProfileFixture(t *testing.T) profileFixture {
	t.Helper()
	directory := t.TempDir()
	cfg := &countingConfig{Config: goravelConfig(t), adds: map[string]int{}}
	sharedFile := filepath.Join(directory, "shared.sqlite")
	cfg.Add("database", map[string]any{
		"default": "shared",
		"connections": map[string]any{
			"shared": map[string]any{"database": sharedFile, "prefix": "", "via": func() (driver.Driver, error) { return nil, nil }},
		},
	})
	cfg.Add("tenancy", map[string]any{"lock_directory": filepath.Join(directory, "locks")})
	pool, err := sql.Open("sqlite3", "file:"+sharedFile)
	if err != nil {
		t.Fatal(err)
	}
	root := &profileORM{testORM: &testORM{pool: pool, configuration: database.Config{Driver: "SQLite", Database: sharedFile}}, config: cfg, built: map[string]*testORM{}}
	root.built["shared"] = root.testORM
	t.Cleanup(root.close)
	manager, err := NewManager(coredatabase.SafeOrm(root), &testSchema{orm: root.testORM}, cfg, fixtureRegistry(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	provisioner := &Provisioner{Manager: manager, Config: cfg, Directory: directory, Servers: map[string]domain.DatabaseServer{domain.MainServer: {Key: domain.MainServer, Connection: "shared"}}}
	return profileFixture{manager, provisioner, cfg}
}

func sqliteRecord(directory string) domain.Database {
	id := uuid.NewString()
	return domain.Database{ID: id, Server: domain.MainServer, Connection: domain.DatabaseConnection(id), Engine: "SQLite", Location: filepath.Join(directory, id+".sqlite")}
}

// TestConcurrentFirstResolutionRegistersProfilesOnce is the PA-03 regression:
// first requests to isolated tenants register their profiles while other
// requests resolve connections and the framework reads profiles. Run it with
// -race; before PERF-F3 viper's map was written and read concurrently.
func TestConcurrentFirstResolutionRegistersProfilesOnce(t *testing.T) {
	f := newProfileFixture(t)
	const databases, callers = 32, 4
	records := map[string]domain.Database{}
	directory := t.TempDir()
	for range databases {
		record := sqliteRecord(directory)
		records[record.Connection] = record
	}
	var lookupsMu sync.Mutex
	lookups := map[string]int{}
	f.manager.SetResolver(func(_ context.Context, name string) (bool, error) {
		lookupsMu.Lock()
		lookups[name]++
		lookupsMu.Unlock()
		record, ok := records[name]
		if !ok {
			return false, nil
		}
		return true, f.provisioner.Register(record)
	})

	start := make(chan struct{})
	stop := make(chan struct{})
	var resolvers, readers sync.WaitGroup
	errs := make(chan error, databases*callers+64)
	for name := range records {
		for range callers {
			resolvers.Go(func() {
				<-start
				if _, err := f.manager.connection(name); err != nil {
					errs <- err
				}
			})
		}
	}
	names := slices.Collect(maps.Keys(records))
	for reader := range 4 {
		readers.Go(func() {
			<-start
			// Other requests check profiles the manager has not cached: an
			// unknown isolated name (resolver miss) and the new names, each
			// a configuration read on every call.
			unknown := domain.DatabaseConnection(uuid.NewString())
			for i := reader; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				if err := f.manager.validateConnection(unknown); err == nil {
					errs <- fmt.Errorf("unknown connection %s validated", unknown)
					return
				}
				_ = f.manager.validateConnection(names[i%len(names)])
			}
		})
	}
	readers.Go(func() {
		<-start
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Goravel's own read path: building an uncached connection
			// under the shared connection lock.
			unlock := coredatabase.LockConnections()
			_ = f.config.GetString("database.connections.shared.prefix")
			_ = f.config.Get("database.connections")
			unlock()
		}
	})
	close(start)
	resolvers.Wait()
	close(stop)
	readers.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for name, record := range records {
		if got := f.config.adds[name]; got != 1 {
			t.Errorf("%s was registered %d times, want once", name, got)
		}
		// The readers call validateConnection directly, so the exact count
		// of one resolver query per build is checked in
		// TestConcurrentFirstUseSharesOneBuild (PERF-F15d).
		if lookups[name] == 0 {
			t.Errorf("%s was never resolved", name)
		}
		if got := f.config.GetString("database.connections." + name + ".database"); got != record.Location {
			t.Errorf("%s points at %q, want %q", name, got, record.Location)
		}
	}
}

// readCounter counts configuration reads of connection profiles.
type readCounter struct {
	*testConfig
	reads atomic.Int64
}

func (c *readCounter) Get(key string, defaults ...any) any {
	if strings.HasPrefix(key, "database.connections.") {
		c.reads.Add(1)
	}
	return c.testConfig.Get(key, defaults...)
}
func (c *readCounter) GetString(key string, defaults ...string) string {
	if strings.HasPrefix(key, "database.connections.") {
		c.reads.Add(1)
	}
	return c.testConfig.GetString(key, defaults...)
}

// A resolved connection is served from the manager's cache without reading
// configuration (and without the shared connection lock).
func TestResolvedConnectionReadsNoConfiguration(t *testing.T) {
	f := newFixture(t)
	counter := &readCounter{testConfig: f.config}
	f.manager.config = counter
	if _, err := f.manager.connection("isolated"); err != nil {
		t.Fatal(err)
	}
	before := counter.reads.Load()
	for range 100 {
		if _, err := f.manager.connection("isolated"); err != nil {
			t.Fatal(err)
		}
	}
	if got := counter.reads.Load() - before; got != 0 {
		t.Fatalf("100 resolved lookups read connection profiles %d times, want 0", got)
	}
}

// Profiles are never repointed: a second registration keeps the first.
func TestRegisterNeverRepointsProfile(t *testing.T) {
	f := newProfileFixture(t)
	record := sqliteRecord(t.TempDir())
	if err := f.provisioner.Register(record); err != nil {
		t.Fatal(err)
	}
	moved := record
	moved.Location = filepath.Join(t.TempDir(), "elsewhere.sqlite")
	if err := f.provisioner.Register(moved); err != nil {
		t.Fatal(err)
	}
	if got := f.config.GetString("database.connections." + record.Connection + ".database"); got != record.Location {
		t.Fatalf("profile points at %q, want %q", got, record.Location)
	}
	if got := f.config.adds[record.Connection]; got != 1 {
		t.Fatalf("profile written %d times, want once", got)
	}
}

// A PostgreSQL record copies the placement server's credentials, with the
// sslmode and schema defaults, and opens nothing.
func TestProvisionerRegisterPostgresCopiesServerProfile(t *testing.T) {
	cfg := goravelConfig(t)
	cfg.Add("database", map[string]any{"connections": map[string]any{
		"tsrv_extra": map[string]any{"host": "db.internal", "port": 5433, "username": "owner", "password": "secret"},
	}})
	p := &Provisioner{Config: cfg, Servers: map[string]domain.DatabaseServer{"extra": {Key: "extra", Connection: "tsrv_extra"}}}
	id := uuid.NewString()
	record := domain.Database{ID: id, Server: "extra", Connection: domain.DatabaseConnection(id), Engine: "PostgreSQL", Location: domain.DatabaseConnection(id)}
	if err := p.Register(record); err != nil {
		t.Fatal(err)
	}
	prefix := "database.connections." + record.Connection + "."
	for key, want := range map[string]any{"host": "db.internal", "port": 5433, "username": "owner", "password": "secret", "sslmode": "disable", "schema": "public", "database": record.Location, "prefix": ""} {
		if got := cfg.Get(prefix + key); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if _, ok := cfg.Get(prefix + "via").(func() (driver.Driver, error)); !ok {
		t.Error("profile has no driver callback")
	}
	missing := record
	missing.Server = "gone"
	missing.ID = uuid.NewString()
	missing.Connection = domain.DatabaseConnection(missing.ID)
	if err := p.Register(missing); err == nil || !strings.Contains(err.Error(), "no longer configured") {
		t.Fatalf("missing server error = %v", err)
	}
}
