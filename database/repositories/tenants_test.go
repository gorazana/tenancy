package repositories

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	contractsdatabase "github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/orm"
	goravelgorm "github.com/goravel/framework/database/gorm"
	"github.com/goravel/sqlite"
	_ "github.com/ncruces/go-sqlite3/embed"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gorazana/core/contracts/security"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// testGrammar is the SQLite grammar without the application JSON service
// (no JSON column is updated here).
type testGrammar struct{ *sqlite.Grammar }

func (testGrammar) CompileJsonColumnsUpdate(values map[string]any) (map[string]any, error) {
	return values, nil
}

// fixture is the repository on a landlord SQLite file opened through
// Goravel's ORM without booting the application; pool runs fixture SQL.
type fixture struct {
	*Tenants
	pool      fixtureSQL
	directory *accountDirectory
}

// Account state belongs to a separate provider. Deliberately no authentication
// tables are created in the repository's SQL database.
type accountDirectory struct {
	security.Accounts
	rows  map[uint]security.Account
	err   error
	calls [][]uint
}

// Find answers installation accounts only: operators are never looked up in
// a tenant's realm.
func (d *accountDirectory) Find(ctx context.Context, ids ...kernelscope.ActorID) (map[kernelscope.ActorID]security.Account, error) {
	call := make([]uint, 0, len(ids))
	for _, id := range ids {
		call = append(call, uint(id))
	}
	d.calls = append(d.calls, call)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kernelscope.From(ctx).Tenant != 0 {
		return nil, errors.New("operators looked up outside installation scope")
	}
	result := make(map[kernelscope.ActorID]security.Account)
	for _, id := range call {
		if account, ok := d.rows[id]; ok {
			result[kernelscope.ActorID(id)] = account
		}
	}
	return result, d.err
}

// status sets the provider's active flag: only "active" is active.
func (d *accountDirectory) status(id uint, status string) {
	account := d.rows[id]
	account.Active = status == "active"
	d.rows[id] = account
}

// fixtureSQL runs fixture statements directly on the test database.
type fixtureSQL struct{ db *gormio.DB }

func (f fixtureSQL) Exec(statement string, args ...any) (int64, error) {
	result := f.db.Exec(statement, args...)
	return result.RowsAffected, result.Error
}

func (f fixtureSQL) Count(statement string, args ...any) (count int64, err error) {
	err = f.db.Raw(statement, args...).Scan(&count).Error
	return count, err
}

// SetMaxOpenConns pins connection-scoped pragmas to one connection.
func (f fixtureSQL) SetMaxOpenConns(n int) {
	if pool, err := f.db.DB(); err == nil {
		pool.SetMaxOpenConns(n)
	}
}

func repositoryFixture(t *testing.T) fixture {
	t.Helper()
	db, err := gormio.Open(sqlite.Open(filepath.Join(t.TempDir(), "landlord.sqlite")), &gormio.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, query := range []string{
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL,slug TEXT NOT NULL UNIQUE,status TEXT NOT NULL,connection TEXT NOT NULL,version INTEGER NOT NULL,pending_connection TEXT NOT NULL DEFAULT '',cleanup_connection TEXT NOT NULL DEFAULT '',tier_code TEXT NOT NULL DEFAULT '',license_status TEXT NOT NULL DEFAULT 'active',license_starts_at DATETIME NULL,license_ends_at DATETIME NULL,archived_at DATETIME NULL,purpose TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE tenant_tiers (code TEXT PRIMARY KEY,name TEXT NOT NULL,description TEXT NOT NULL,active BOOLEAN NOT NULL)`,
		`CREATE TABLE tenant_domains (host TEXT PRIMARY KEY,tenant_id INTEGER NOT NULL REFERENCES tenants(id),is_primary BOOLEAN NOT NULL DEFAULT 0)`,
		`CREATE UNIQUE INDEX tenant_domains_one_primary ON tenant_domains (tenant_id) WHERE is_primary`,
		`CREATE TABLE tenant_landlord_access (tenant_id INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,user_id INTEGER NOT NULL,PRIMARY KEY (tenant_id,user_id))`,
		`CREATE TABLE tenant_database_claims (connection TEXT PRIMARY KEY,tenant_id INTEGER NOT NULL REFERENCES tenants(id))`,
		`CREATE TABLE tenant_databases (id TEXT PRIMARY KEY,server TEXT NOT NULL DEFAULT '',connection TEXT NOT NULL UNIQUE,engine TEXT NOT NULL,location TEXT NOT NULL,created_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE tenant_tier_servers (tier_code TEXT PRIMARY KEY REFERENCES tenant_tiers(code) ON DELETE CASCADE,server TEXT NOT NULL)`,
		`CREATE TABLE tenant_profiles (tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,address TEXT NOT NULL DEFAULT '',city TEXT NOT NULL DEFAULT '',region TEXT NOT NULL DEFAULT '',postal_code TEXT NOT NULL DEFAULT '',country TEXT NOT NULL DEFAULT '',phone TEXT NOT NULL DEFAULT '',email TEXT NOT NULL DEFAULT '',website TEXT NOT NULL DEFAULT '',contact TEXT NOT NULL DEFAULT '',motto TEXT NOT NULL DEFAULT '',logo_path TEXT NOT NULL DEFAULT '',updated_at INTEGER NOT NULL DEFAULT 0)`,
	} {
		if _, err := pool.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	directory := &accountDirectory{rows: map[uint]security.Account{
		41: {ID: 41, Name: "First operator", Email: "first@example.test", Active: true},
		42: {ID: 42, Name: "Second operator", Email: "second@example.test", Active: true},
	}}
	repo := &Tenants{shared: "shared", accounts: func() security.Accounts { return directory }, query: func(ctx context.Context) orm.Query {
		return goravelgorm.NewQuery(ctx, nil, contractsdatabase.Config{Driver: "sqlite"}, db.WithContext(ctx), testGrammar{sqlite.NewGrammar(nil, "")}, nil, nil, nil, nil)
	}}
	return fixture{Tenants: repo, pool: fixtureSQL{db: db}, directory: directory}
}

func TestProfilesTierServersAndDatabaseRegistry(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Org", "org", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := repo.Profile(ctx, tenant.ID); err != nil || p != (domain.Profile{}) {
		t.Fatalf("missing profile %+v %v", p, err)
	}
	if err = repo.SetLogo(ctx, tenant.ID, "logo.png"); err != nil {
		t.Fatal(err)
	}
	if err = repo.SaveProfile(ctx, tenant.ID, domain.Profile{City: "Town", Email: "org@example.test", LogoPath: "ignored.png"}); err != nil {
		t.Fatal(err)
	}
	p, err := repo.Profile(ctx, tenant.ID)
	if err != nil || p.City != "Town" || p.Email != "org@example.test" || p.LogoPath != "logo.png" || p.UpdatedAt == nil {
		t.Fatalf("profile %+v %v", p, err)
	}
	other, err := repo.Create(ctx, "Other", "other", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.SaveProfile(ctx, other.ID, domain.Profile{Motto: "Hello", LogoPath: "kept.png"}); err != nil {
		t.Fatal(err)
	}
	if p, err = repo.Profile(ctx, other.ID); err != nil || p.Motto != "Hello" || p.LogoPath != "kept.png" {
		t.Fatalf("inserted profile %+v %v", p, err)
	}
	if err = repo.SaveTier(ctx, contracts.TierInput{Code: "gold", Name: "Gold", Active: true}); err != nil {
		t.Fatal(err)
	}
	if err = repo.SaveTier(ctx, contracts.TierInput{Code: "gold", Name: "Gold plus", Active: false}); err != nil {
		t.Fatal(err)
	}
	if tiers, err := repo.Tiers(ctx); err != nil || len(tiers) != 1 || tiers[0].Name != "Gold plus" || tiers[0].Active {
		t.Fatalf("tier upsert %+v %v", tiers, err)
	}
	for _, server := range []string{"east", "west"} {
		if err = repo.SetTierServer(ctx, "gold", server); err != nil {
			t.Fatal(err)
		}
	}
	if servers, err := repo.TierServers(ctx); err != nil || len(servers) != 1 || servers["gold"] != "west" {
		t.Fatalf("tier servers %v %v", servers, err)
	}
	if err = repo.SetTierServer(ctx, "gold", "main"); err != nil {
		t.Fatal(err)
	}
	if servers, err := repo.TierServers(ctx); err != nil || len(servers) != 0 {
		t.Fatalf("cleared tier servers %v %v", servers, err)
	}
	if databases, err := repo.Databases(ctx); err != nil || databases != nil {
		t.Fatalf("empty registry %v %v", databases, err)
	}
	if err = repo.AddDatabase(ctx, domain.Database{ID: "b", Connection: "tdb_b", Engine: "sqlite", Location: "/synthetic/b", CreatedAt: time.Unix(200, 0)}); err != nil {
		t.Fatal(err)
	}
	if err = repo.AddDatabase(ctx, domain.Database{ID: "a", Connection: "tdb_a", Engine: "sqlite", Location: "/synthetic/a", CreatedAt: time.Unix(100, 0)}); err != nil {
		t.Fatal(err)
	}
	if databases, err := repo.Databases(ctx); err != nil || len(databases) != 2 || databases[0].ID != "a" {
		t.Fatalf("registry order %+v %v", databases, err)
	}
	if err = repo.RemoveDatabase(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err = repo.ReserveConnection(ctx, tenant.ID, "identity"); err != nil {
		t.Fatal(err)
	}
	if owner, err := repo.IdentityOwner(ctx, "identity"); err != nil || owner != tenant.ID {
		t.Fatalf("identity owner %d %v", owner, err)
	}
	if owner, err := repo.IdentityOwner(ctx, "unclaimed"); err != nil || owner != 0 {
		t.Fatalf("unclaimed owner %d %v", owner, err)
	}
	if _, err = repo.pool.Exec("UPDATE tenants SET pending_connection = 'next' WHERE id = ?", tenant.ID); err != nil {
		t.Fatal(err)
	}
	owners, err := repo.DatabaseOwners(ctx)
	if err != nil || owners["shared"] == 0 || owners["next"] != tenant.ID {
		t.Fatalf("owners %v %v", owners, err)
	}
	if err = repo.SetStatus(ctx, tenant.ID, domain.StatusSuspended); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("status change during a move: %v", err)
	}
	if err = repo.SetStatus(ctx, other.ID, domain.StatusSuspended); err != nil {
		t.Fatal(err)
	}
	if list, err := repo.List(ctx); err != nil || len(list) != 2 || list[1].Status != domain.StatusSuspended || list[1].Version != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
}

func TestLandlordMetadataMembershipDomainsAndExclusiveClaims(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	first, err := repo.Create(ctx, "First Tenant", "FIRST-tenant", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.Create(ctx, "Second Tenant", "second-tenant", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if first.Slug != "first-tenant" || first.Version != 1 {
		t.Fatalf("unexpected tenant: %+v", first)
	}
	if _, err := repo.Create(ctx, "Unknown owner", "unknown", "shared", 999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	if err := repo.AddMember(ctx, first.ID, 42); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddMember(ctx, first.ID, 42); err != nil {
		t.Fatal("membership was not idempotent:", err)
	}
	if err := repo.AddMember(ctx, first.ID, 999); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	if member, err := repo.IsMember(ctx, first.ID, 41); err != nil || !member {
		t.Fatalf("owner membership: %t,%v", member, err)
	}
	if tenants, err := repo.ListForUser(ctx, 42); err != nil || len(tenants) != 2 {
		t.Fatalf("memberships: %v,%v", tenants, err)
	}
	if err := repo.AddDomain(ctx, first.ID, "TENANT.example.com:3000"); err != nil {
		t.Fatal(err)
	}
	if found, err := repo.FindByHost(ctx, "tenant.example.com:8443"); err != nil || found.ID != first.ID {
		t.Fatalf("domain resolution: %v,%v", found, err)
	}
	if err := repo.AddDomain(ctx, second.ID, "tenant.example.com"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, first.ID, "isolated"); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, second.ID, "isolated"); !errors.Is(err, domain.ErrConnectionInUse) {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, first.ID, "isolated"); err != nil {
		t.Fatal("claim not idempotent:", err)
	}
}
func TestMoveCompareAndSwapAndClaimRelease(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Isolated Tenant", "isolated", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.pool.Exec("UPDATE tenants SET connection = 'old-db' WHERE id = ?", tenant.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, tenant.ID, "identity-old-db"); err != nil {
		t.Fatal(err)
	}
	other, err := repo.Create(ctx, "Other Tenant", "other", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.StartMove(ctx, tenant.ID, tenant.Version+1, "shared", ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := repo.StartMove(ctx, tenant.ID, tenant.Version, "shared", ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, other.ID, "identity-old-db"); !errors.Is(err, domain.ErrConnectionInUse) {
		t.Fatal("released active source claim:", err)
	}
	if err := repo.Cutover(ctx, tenant.ID, tenant.Version, "wrong-target"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := repo.Cutover(ctx, tenant.ID, tenant.Version, "shared"); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.Get(ctx, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Connection != "shared" || stored.CleanupConnection != "old-db" || stored.Version != 2 || stored.Status != domain.StatusActive {
		t.Fatalf("bad cutover metadata: %+v", stored)
	}
	if err := repo.ClearCleanup(ctx, tenant.ID, "wrong-source", "identity-old-db"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, other.ID, "identity-old-db"); !errors.Is(err, domain.ErrConnectionInUse) {
		t.Fatal("failed cleanup CAS released retired claim:", err)
	}
	if err := repo.ClearCleanup(ctx, tenant.ID, "old-db", "identity-old-db"); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReserveConnection(ctx, other.ID, "identity-old-db"); err != nil {
		t.Fatal("retired claim was not released:", err)
	}
}

func TestDeletedLandlordUsersCannotReuseDanglingMemberships(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Tenant", "tenant", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	delete(repo.directory.rows, 41)
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || member {
		t.Fatalf("deleted account retained tenant access: %t,%v", member, err)
	}
	if tenants, err := repo.ListForUser(ctx, 41); err != nil || len(tenants) != 0 {
		t.Fatalf("deleted account retained membership list: %v,%v", tenants, err)
	}
}

func TestInactiveLandlordUsersLoseMembershipEffect(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Org", "org", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || !member {
		t.Fatalf("active owner lost access: %t,%v", member, err)
	}
	repo.directory.status(41, "inactive")
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || member {
		t.Fatalf("inactive account retained tenant access: %t,%v", member, err)
	}
	if tenants, err := repo.ListForUser(ctx, 41); err != nil || len(tenants) != 0 {
		t.Fatalf("inactive account retained membership list: %v,%v", tenants, err)
	}
	// Re-adding an existing inactive member is idempotent, not "not found".
	if err := repo.AddMember(ctx, tenant.ID, 41); err != nil {
		t.Fatalf("re-adding inactive member: %v", err)
	}
	repo.directory.status(41, "active")
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || !member {
		t.Fatalf("reactivated account did not regain access: %t,%v", member, err)
	}
}

func TestDatabaseByConnectionReadsOneRecord(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	for i, connection := range []string{"tdb_first", "tdb_second"} {
		if err := repo.AddDatabase(ctx, domain.Database{ID: fmt.Sprintf("id-%d", i), Server: "primary", Connection: connection, Engine: "sqlite", Location: "/synthetic/" + connection, CreatedAt: time.Unix(int64(100+i), 0)}); err != nil {
			t.Fatal(err)
		}
	}
	found, err := repo.DatabaseByConnection(ctx, "tdb_second")
	if err != nil || found.ID != "id-1" || found.Server != "primary" || found.Location != "/synthetic/tdb_second" || found.CreatedAt.Unix() != 101 {
		t.Fatalf("found %+v %v", found, err)
	}
	if _, err := repo.DatabaseByConnection(ctx, "tdb_missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing connection: %v", err)
	}
}

func TestTenantLookupsJoinTierState(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Org", "org", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AddDomain(ctx, tenant.ID, "org.example.test"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO tenant_tiers (code,name,description,active) VALUES ('on','On','',1),('off','Off','',0)`,
	} {
		if _, err := repo.pool.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]bool{"": false, "on": true, "off": false, "missing": false} {
		if _, err := repo.pool.Exec("UPDATE tenants SET tier_code = ? WHERE id = ?", code, tenant.ID); err != nil {
			t.Fatal(err)
		}
		byID, err := repo.Get(ctx, tenant.ID)
		if err != nil || byID.TierCode != code || byID.TierActive != want {
			t.Fatalf("Get tier %q: %+v %v", code, byID, err)
		}
		byHost, err := repo.FindByHost(ctx, "ORG.example.test")
		if err != nil || byHost.ID != tenant.ID || byHost.TierActive != want {
			t.Fatalf("FindByHost tier %q: %+v %v", code, byHost, err)
		}
		// An inactive or unknown tier blocks access; no tier is allowed.
		if blocked := byHost.CheckAccessAt(time.Now()) != nil; blocked != (code == "off" || code == "missing") {
			t.Fatalf("tier %q access blocked = %t", code, blocked)
		}
	}
	if _, err := repo.FindByHost(ctx, "unknown.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown host: %v", err)
	}
}

func TestMoveStartClaimsAndPendingJournalAreAtomic(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	tenant, err := repo.Create(ctx, "Atomic Tenant", "atomic", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.Create(ctx, "Other Tenant", "other", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.StartMove(ctx, tenant.ID, tenant.Version+1, "isolated", "physical-target"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	var count int64
	if count, err = repo.pool.Count("SELECT COUNT(*) FROM tenant_database_claims WHERE connection = 'physical-target'"); err != nil || count != 0 {
		t.Fatalf("failed CAS leaked physical claim: count=%d err=%v", count, err)
	}
	if err = repo.ReserveConnection(ctx, other.ID, "physical-target"); err != nil {
		t.Fatal(err)
	}
	if err = repo.StartMove(ctx, tenant.ID, tenant.Version, "isolated", "physical-target"); !errors.Is(err, domain.ErrConnectionInUse) {
		t.Fatal(err)
	}
	stored, err := repo.Get(ctx, tenant.ID)
	if err != nil || stored.Status != domain.StatusActive || stored.PendingConnection != "" {
		t.Fatalf("claim collision changed active tenant: %+v %v", stored, err)
	}
	if err = repo.ReleaseConnection(ctx, other.ID, "physical-target"); err != nil {
		t.Fatal(err)
	}
	if err = repo.StartMove(ctx, tenant.ID, tenant.Version, "isolated", "physical-target"); err != nil {
		t.Fatal(err)
	}
	stored, err = repo.Get(ctx, tenant.ID)
	if err != nil || stored.Status != domain.StatusMoving || stored.PendingConnection != "isolated" {
		t.Fatalf("missing durable move journal: %+v %v", stored, err)
	}
	if err = repo.ReserveConnection(ctx, other.ID, "physical-target"); !errors.Is(err, domain.ErrConnectionInUse) {
		t.Fatal("committed move has no exclusive claim:", err)
	}
}

// PERF-015: IDsAfter is the keyset page of bounded tenant sweeps: ascending
// IDs after the cursor, at most limit, never archived tenants; AllIDsAfter
// includes them.
func TestIDsAfterPagesNonArchivedTenants(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := context.Background()
	for id := uint(50); id <= 56; id++ {
		repo.directory.rows[id] = security.Account{ID: kernelscope.ActorID(id), Active: true}
	}
	var ids []uint
	for i := range 7 {
		tenant, err := repo.Create(ctx, fmt.Sprintf("Synthetic %d", i), fmt.Sprintf("synthetic-%d", i), "shared", uint(50+i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tenant.ID)
	}
	if _, err := repo.pool.Exec("UPDATE tenants SET status = ? WHERE id = ?", domain.StatusArchived, ids[2]); err != nil {
		t.Fatal(err)
	}
	var seen []uint
	after := uint(0)
	for pages := 0; ; pages++ {
		page, err := repo.IDsAfter(ctx, after, 2)
		if err != nil || len(page) > 2 || pages > 5 {
			t.Fatalf("page after %d: %v, %v", after, page, err)
		}
		if len(page) == 0 {
			break
		}
		seen = append(seen, page...)
		after = page[len(page)-1]
	}
	want := append(append([]uint{}, ids[:2]...), ids[3:]...)
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("pages = %v, want %v", seen, want)
	}
	if page, err := repo.IDsAfter(ctx, 0, 0); err != nil || len(page) != 0 {
		t.Fatalf("zero limit: %v, %v", page, err)
	}
	// ADR-23 R61.5: AllIDsAfter, the store walk, keeps archived tenants.
	all, err := repo.AllIDsAfter(ctx, ids[1], 2)
	if err != nil || fmt.Sprint(all) != fmt.Sprint(ids[2:4]) {
		t.Fatalf("AllIDsAfter = %v, %v; want %v", all, err, ids[2:4])
	}
}
