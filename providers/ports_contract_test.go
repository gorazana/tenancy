package providers

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	"github.com/goravel/framework/contracts/binding"
	contractsdatabase "github.com/goravel/framework/contracts/database"
	contractsorm "github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
	goravelgorm "github.com/goravel/framework/database/gorm"
	"github.com/goravel/framework/foundation"
	"github.com/goravel/sqlite"
	_ "github.com/ncruces/go-sqlite3/embed"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gorazana/core/contracts/security"
	securityfake "github.com/gorazana/core/contracts/security/fake"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/contracts/tenancy/contracttest"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/module/manifest"

	"github.com/gorazana/tenancy/database/repositories"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

// portsORM is Goravel's query API on the fixture's one SQLite file, the
// landlord and the "shared" tenant store at once.
type portsORM struct {
	contractsorm.Orm
	db   *gormio.DB
	path string
	ctx  context.Context
}

func (o portsORM) WithContext(ctx context.Context) contractsorm.Orm { o.ctx = ctx; return o }
func (o portsORM) Connection(string) contractsorm.Orm               { return o }
func (o portsORM) Config() contractsdatabase.Config {
	return contractsdatabase.Config{Driver: "SQLite", Database: o.path}
}
func (o portsORM) DB() (*sql.DB, error) { return o.db.DB() }
func (o portsORM) Query() contractsorm.Query {
	ctx := o.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return goravelgorm.NewQuery(ctx, nil, contractsdatabase.Config{Driver: "sqlite"}, o.db.WithContext(ctx), transferGrammar{sqlite.NewGrammar(nil, "")}, nil, nil, nil, nil)
}

type portsSchema struct{ schema.Schema }

// portsFixture is the real tenancy.tenants and tenancy.stores providers'
// implementations on a SQLite landlord: the tenant repository, file locks,
// the storage manager and core's database.Scoped.
type portsFixture struct {
	app     *foundation.Application
	repo    *repositories.Tenants
	locks   *storage.Locks
	tenants *usecases.Tenants
	stores  *usecases.Stores
	db      *gormio.DB
	next    int
}

func newPortsFixture(t *testing.T) *portsFixture {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, "landlord.sqlite")
	db, err := gormio.Open(sqlite.Open(path), &gormio.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	for _, query := range []string{
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL,slug TEXT NOT NULL UNIQUE,status TEXT NOT NULL,connection TEXT NOT NULL,version INTEGER NOT NULL,pending_connection TEXT NOT NULL DEFAULT '',cleanup_connection TEXT NOT NULL DEFAULT '',tier_code TEXT NOT NULL DEFAULT '',license_status TEXT NOT NULL DEFAULT 'active',license_starts_at DATETIME NULL,license_ends_at DATETIME NULL,archived_at DATETIME NULL,purpose TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE tenant_domains (host TEXT PRIMARY KEY,tenant_id INTEGER NOT NULL REFERENCES tenants(id),is_primary BOOLEAN NOT NULL DEFAULT 0)`,
		`CREATE TABLE tenant_tiers (code TEXT PRIMARY KEY,name TEXT NOT NULL,description TEXT NOT NULL,active BOOLEAN NOT NULL)`,
		`CREATE TABLE tenant_database_claims (connection TEXT PRIMARY KEY,tenant_id INTEGER NOT NULL REFERENCES tenants(id))`,
		`CREATE TABLE tenant_restore_claims (tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id),operation_id TEXT NOT NULL,claimed_at INTEGER NOT NULL)`,
		`CREATE TABLE values_fixture (tenant_id INTEGER NOT NULL,value TEXT NOT NULL)`,
	} {
		if _, err := pool.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	cfg := frameworkconfig.NewApplication(filepath.Join(directory, "missing.env"))
	cfg.Add("database.default", "shared")
	cfg.Add("database.connections.shared", map[string]any{"driver": "sqlite", "database": path, "prefix": ""})
	cfg.Add("tenancy.lock_directory", filepath.Join(directory, "locks"))
	app := &foundation.Application{Container: foundation.NewContainer()}
	app.Instance(binding.Config, cfg)
	landlord := portsORM{db: db, path: path}
	app.Instance(binding.Orm, landlord)
	repo, err := repositories.NewTenants(landlord, "shared", nil)
	if err != nil {
		t.Fatal(err)
	}
	locks, err := storage.NewLocks(landlord, filepath.Join(directory, "locks"), storage.LockLimitsFrom(cfg))
	if err != nil {
		t.Fatal(err)
	}
	core := module.New([]byte(fmt.Sprintf(`{"schema":2,"key":"core","package":%q,"version":%q,"core":%q,"title":"Core","summary":"Ports fixture"}`, manifest.CorePackage, module.CoreVersion, "^"+module.CoreVersion)))
	manager, err := storage.NewManager(landlord, portsSchema{}, cfg, module.NewRegistry(core))
	if err != nil {
		t.Fatal(err)
	}
	resolve := usecases.NewResolve(repo, locks)
	tenants := usecases.NewTenants(resolve, repo, []string{"admin.example.test"}, func() string { return usecases.ModeMulti }, func() uint { return 0 })
	stores := usecases.NewStores(repo, manager)
	app.Instance(coretenancy.TenantsBinding, tenants)
	app.Instance(coretenancy.StoresBinding, stores)
	return &portsFixture{app: app, repo: repo, locks: locks, tenants: tenants, stores: stores, db: db}
}

func (f *portsFixture) create(t *testing.T, n int) []scope.TenantID {
	t.Helper()
	ctx := scope.WithActor(t.Context(), scope.Actor{Kind: scope.System})
	var ids []scope.TenantID
	for range n {
		f.next++
		slug := fmt.Sprintf("tenant-%d", f.next)
		tenant, err := f.repo.Create(ctx, slug, slug, "shared", 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.repo.AddDomain(ctx, tenant.ID, slug+".example.test"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, scope.TenantID(tenant.ID))
	}
	return ids
}

func (f *portsFixture) suspend(t *testing.T, id scope.TenantID) {
	t.Helper()
	if err := f.repo.SetStatus(t.Context(), uint(id), domain.StatusSuspended); err != nil {
		t.Fatal(err)
	}
}

// busy marks a transfer in progress, as Transfer.StartMove does.
func (f *portsFixture) busy(t *testing.T, id scope.TenantID) func() {
	t.Helper()
	if err := f.db.Exec("UPDATE tenants SET status = ?, pending_connection = ? WHERE id = ?", domain.StatusMoving, "target", uint(id)).Error; err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := f.db.Exec("UPDATE tenants SET status = ?, pending_connection = '' WHERE id = ?", domain.StatusActive, uint(id)).Error; err != nil {
			t.Error(err)
		}
	}
}

type tenantsFixture struct{ *portsFixture }

func (f tenantsFixture) Tenants() coretenancy.Tenants { return f.tenants }
func (tenantsFixture) Reduced() bool                  { return false }
func (f tenantsFixture) Create(t *testing.T, n int) []scope.TenantID {
	return f.create(t, n)
}
func (tenantsFixture) Request(host string) security.Request {
	return &securityfake.Request{HostName: host}
}
func (tenantsFixture) Host(_ *testing.T, id scope.TenantID) string {
	return fmt.Sprintf("tenant-%d.example.test", id)
}
func (tenantsFixture) InstallationHost() string                      { return "admin.example.test" }
func (tenantsFixture) UnknownHost() string                           { return "nowhere.example.test" }
func (tenantsFixture) InvalidHost() string                           { return "bad host" }
func (f tenantsFixture) Suspend(t *testing.T, id scope.TenantID)     { f.suspend(t, id) }
func (f tenantsFixture) Busy(t *testing.T, id scope.TenantID) func() { return f.busy(t, id) }
func (f tenantsFixture) Exclusive(ctx context.Context, id scope.TenantID) (func(), error) {
	_, release, err := f.locks.Acquire(ctx, fmt.Sprintf("tenant:%d", id), true)
	return release, err
}

// Reassign moves host as domain management does (ADR-23 R61.1): the owner's
// exclusive operation lock is held while the binding is removed, then the
// host is added to the new tenant, which needs no lock of that tenant.
func (f tenantsFixture) Reassign(t *testing.T, host string, to scope.TenantID) error {
	ctx := scope.WithActor(context.Background(), scope.Actor{Kind: scope.System})
	owner, err := f.repo.FindByHost(ctx, host)
	if err != nil {
		return err
	}
	locked, release, err := f.locks.Acquire(ctx, fmt.Sprintf("tenant:%d", owner.ID), true)
	if err != nil {
		return err
	}
	err = f.repo.RemoveDomain(locked, owner.ID, host)
	release()
	if err != nil {
		return err
	}
	return f.repo.AddDomain(ctx, uint(to), host)
}

func TestTenantsPassesCoreSuite(t *testing.T) {
	contracttest.Tenants(t, func(t *testing.T) contracttest.TenantsFixture {
		return tenantsFixture{newPortsFixture(t)}
	})
}

type storesFixture struct {
	*portsFixture
	ids []scope.TenantID
}

func (f *storesFixture) Stores() coretenancy.Stores { return f.stores }
func (f *storesFixture) WorkTenants() coretenancy.Tenants {
	return f.tenants
}
func (f *storesFixture) Archive(t *testing.T, id scope.TenantID) {
	t.Helper()
	if err := f.repo.ArchiveTenant(t.Context(), uint(id), true); err != nil {
		t.Fatal(err)
	}
}
func (*storesFixture) Reduced() bool { return false }
func (f *storesFixture) Tenants(t *testing.T) []scope.TenantID {
	if f.ids == nil {
		f.ids = f.create(t, 2)
	}
	return f.ids
}
func (f *storesFixture) Suspend(t *testing.T, id scope.TenantID)     { f.suspend(t, id) }
func (f *storesFixture) Busy(t *testing.T, id scope.TenantID) func() { return f.busy(t, id) }
func (f *storesFixture) Enter(t *testing.T, id scope.TenantID) context.Context {
	t.Helper()
	ctx, release, err := f.tenants.Enter(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return ctx
}
func (f *storesFixture) Write(t *testing.T, ctx context.Context, value string) {
	t.Helper()
	db, err := coredatabase.Scoped(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO "+db.Name("values_fixture")+" (tenant_id, value) VALUES (?, ?)", db.Tenant(), value); err != nil {
		t.Fatal(err)
	}
}
func (f *storesFixture) Read(t *testing.T, ctx context.Context) []string {
	t.Helper()
	db, err := coredatabase.Scoped(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	if err := db.Table("values_fixture").Pluck("value", &values); err != nil {
		t.Fatal(err)
	}
	return values
}

func TestStoresPassesCoreSuiteThroughScoped(t *testing.T) {
	contracttest.Stores(t, func(t *testing.T) contracttest.StoresFixture {
		f := newPortsFixture(t)
		useApp(t, f.app)
		return &storesFixture{portsFixture: f}
	})
}

// useApp makes app the running application database.Scoped reads.
func useApp(t *testing.T, app *foundation.Application) {
	t.Helper()
	previous := foundation.App
	foundation.App = app
	t.Cleanup(func() { foundation.App = previous })
}

// Locate answers NotFound for an unknown tenant and Unavailable while a
// restore holds the tenant (ADR-23 R60.8).
func TestLocateRefusesUnknownAndRestoringTenants(t *testing.T) {
	f := newPortsFixture(t)
	ids := f.create(t, 1)
	if _, err := f.stores.Locate(t.Context(), ids[0]+100); errs.KindOf(err) != errs.NotFound {
		t.Fatalf("Locate(unknown) error = %v; want NotFound", err)
	}
	if _, err := f.stores.Locate(t.Context(), 0); errs.KindOf(err) != errs.Invalid {
		t.Fatalf("Locate(0) error = %v; want Invalid", err)
	}
	if err := f.db.Exec("INSERT INTO tenant_restore_claims (tenant_id, operation_id, claimed_at) VALUES (?, 'op', 1)", uint(ids[0])).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Locate(t.Context(), ids[0]); errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("Locate(restoring) error = %v; want Unavailable", err)
	}
	if err := f.db.Exec("DELETE FROM tenant_restore_claims").Error; err != nil {
		t.Fatal(err)
	}
	store, err := f.stores.Locate(t.Context(), ids[0])
	if err != nil || store != (coretenancy.Store{Connection: "shared"}) {
		t.Fatalf("Locate = %+v, %v", store, err)
	}
}
