package providers

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	contractsdatabase "github.com/goravel/framework/contracts/database"
	contractsorm "github.com/goravel/framework/contracts/database/orm"
	goravelgorm "github.com/goravel/framework/database/gorm"
	"github.com/goravel/sqlite"
	_ "github.com/ncruces/go-sqlite3/embed"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gorazana/core/contracts/security"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/database/repositories"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

type transferORM struct {
	contractsorm.Orm
	db  *gormio.DB
	ctx context.Context
}

func (o transferORM) WithContext(ctx context.Context) contractsorm.Orm { o.ctx = ctx; return o }
func (transferORM) Config() contractsdatabase.Config {
	return contractsdatabase.Config{Driver: "SQLite"}
}
func (o transferORM) Query() contractsorm.Query {
	return goravelgorm.NewQuery(o.ctx, nil, contractsdatabase.Config{Driver: "sqlite"}, o.db.WithContext(o.ctx), transferGrammar{sqlite.NewGrammar(nil, "")}, nil, nil, nil, nil)
}

type transferGrammar struct{ *sqlite.Grammar }

func (transferGrammar) CompileJsonColumnsUpdate(values map[string]any) (map[string]any, error) {
	return values, nil
}

type transferAccounts struct{ security.Accounts }

func (transferAccounts) Find(context.Context, ...scope.ActorID) (map[scope.ActorID]security.Account, error) {
	return nil, fmt.Errorf("unexpected account-directory lookup during an admitted transfer")
}

// Fault injection surrounds the real repository writes. All successful state
// changes below run the existing SQL implementation, not a copied journal.
type transferJournal struct {
	*repositories.Tenants
	fail   map[string]error
	writes []string
}

func (r *transferJournal) StartMove(ctx context.Context, id uint, version uint64, target, identity string) error {
	r.writes = append(r.writes, "start")
	if err := r.fail["start"]; err != nil {
		return err
	}
	return r.Tenants.StartMove(ctx, id, version, target, identity)
}
func (r *transferJournal) Cutover(ctx context.Context, id uint, version uint64, target string) error {
	r.writes = append(r.writes, "cutover")
	if err := r.fail["cutover"]; err != nil {
		return err
	}
	return r.Tenants.Cutover(ctx, id, version, target)
}
func (r *transferJournal) ClearCleanup(ctx context.Context, id uint, source, identity string) error {
	r.writes = append(r.writes, "clear")
	if err := r.fail["clear"]; err != nil {
		return err
	}
	return r.Tenants.ClearCleanup(ctx, id, source, identity)
}

type transferLockKey struct{}
type transferLocks struct{ held, acquired int }

func (l *transferLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if key != "tenant:7" || !exclusive {
		return nil, nil, fmt.Errorf("unexpected transfer lock %q exclusive=%v", key, exclusive)
	}
	l.held++
	l.acquired++
	return context.WithValue(ctx, transferLockKey{}, true), func() { l.held-- }, nil
}

// Storage is an adapter control. The tests exercise the real Databases and
// Transfer use cases and the actual persisted owner journal above; the existing
// storage package keeps its independent batch, identity and isolation tests.
type transferStore struct {
	rows             map[string]map[uint][]int
	copies, cleanups int
	resumes          []bool
	copyErr          error
	copyHook         func(context.Context) error
	contextOK        bool
}

func (*transferStore) SharedConnection() string { return "shared" }
func (*transferStore) Identity(_ context.Context, connection string) (string, error) {
	return "physical-" + connection, nil
}
func (s *transferStore) Prepare(ctx context.Context, _ string) error {
	s.contextOK = ctx.Value(transferLockKey{}) == true && scope.From(ctx).Actor.ID == 41 && scope.From(ctx).Tenant == 0 && coredatabase.FailuresFrom(ctx) == nil
	return ctx.Err()
}
func (*transferStore) ValidateTransfer(context.Context, string, string) error { return nil }
func (s *transferStore) Empty(_ context.Context, connection string, tenant uint) (bool, error) {
	return len(s.rows[connection][tenant]) == 0, nil
}
func (s *transferStore) Copy(ctx context.Context, tenant uint, from, to string, resume bool) error {
	s.copies++
	s.resumes = append(s.resumes, resume)
	if s.copyHook != nil {
		if err := s.copyHook(ctx); err != nil {
			return err
		}
	}
	if s.copyErr != nil {
		return s.copyErr
	}
	if s.rows[to] == nil {
		s.rows[to] = map[uint][]int{}
	}
	s.rows[to][tenant] = slices.Clone(s.rows[from][tenant])
	return nil
}
func (s *transferStore) Cleanup(_ context.Context, connection string, tenant uint) error {
	s.cleanups++
	delete(s.rows[connection], tenant)
	return nil
}

func transferStorageFixture(t *testing.T) (*transferJournal, *transferStore, *transferLocks, *usecases.Databases) {
	t.Helper()
	db, err := gormio.Open(sqlite.Open(filepath.Join(t.TempDir(), "transfer.sqlite")), &gormio.Config{Logger: logger.Discard})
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
		`CREATE TABLE tenant_tiers (code TEXT PRIMARY KEY,name TEXT NOT NULL,description TEXT NOT NULL,active BOOLEAN NOT NULL)`,
		`CREATE TABLE tenant_database_claims (connection TEXT PRIMARY KEY,tenant_id INTEGER NOT NULL REFERENCES tenants(id))`,
		`CREATE TABLE tenant_restore_claims (tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id),operation_id TEXT NOT NULL,claimed_at INTEGER NOT NULL)`,
	} {
		if _, err := pool.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	for _, tenant := range []entities.Tenant{
		{ID: 7, Name: "Moving", Slug: "moving", Status: domain.StatusActive, Connection: "shared", Version: 1, LicenseStatus: domain.LicenseActive},
		{ID: 8, Name: "Neighbour", Slug: "neighbour", Status: domain.StatusActive, Connection: "shared", Version: 4, LicenseStatus: domain.LicenseActive},
	} {
		if err := db.Create(&tenant).Error; err != nil {
			t.Fatal(err)
		}
	}
	repository, err := repositories.NewTenants(transferORM{db: db}, "shared", transferAccounts{})
	if err != nil {
		t.Fatal(err)
	}
	journal := &transferJournal{Tenants: repository, fail: map[string]error{}}
	storage := &transferStore{rows: map[string]map[uint][]int{"shared": {7: {11, 12, 13}, 8: {81, 82}}, "isolated": {}}}
	locks := &transferLocks{}
	mover := usecases.NewTransfer(journal, storage, locks)
	databases := usecases.NewDatabases(nil, nil, nil, journal, mover, []string{"shared", "isolated"}, "shared")
	return journal, storage, locks, databases
}

func transferState(t *testing.T, journal *transferJournal) domain.Tenant {
	t.Helper()
	tenant, err := journal.Get(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	return *tenant
}

func assertTransferNeighbour(t *testing.T, journal *transferJournal, storage *transferStore) {
	t.Helper()
	tenant, err := journal.Get(t.Context(), 8)
	if err != nil {
		t.Fatal(err)
	}
	if tenant.Status != domain.StatusActive || tenant.Connection != "shared" || tenant.PendingConnection != "" || tenant.CleanupConnection != "" || tenant.Version != 4 || !slices.Equal(storage.rows["shared"][8], []int{81, 82}) || len(storage.rows["isolated"][8]) != 0 {
		t.Fatalf("transfer crossed its tenant: %+v, source=%v, target=%v", tenant, storage.rows["shared"][8], storage.rows["isolated"][8])
	}
}
