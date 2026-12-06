package usecases

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type purgeTenants struct {
	contracts.Repository
	tenants  []domain.Tenant
	restores map[uint]string
}

func (r *purgeTenants) List(context.Context) ([]domain.Tenant, error) {
	return slices.Clone(r.tenants), nil
}
func (r *purgeTenants) Get(_ context.Context, id uint) (*domain.Tenant, error) {
	for _, tenant := range r.tenants {
		if tenant.ID == id {
			return &tenant, nil
		}
	}
	return nil, domain.ErrNotFound
}

// The fake is a contracts.RestoreClaims source for checkRestore.
func (r *purgeTenants) RestoreClaim(_ context.Context, id uint) (string, error) {
	return r.restores[id], nil
}
func (r *purgeTenants) Claim(context.Context, uint, string) error               { return nil }
func (r *purgeTenants) ReleaseRestoreClaim(context.Context, uint, string) error { return nil }
func (r *purgeTenants) ClaimedOperations(context.Context) ([]string, error)     { return nil, nil }

var _ contracts.RestoreClaims = (*purgeTenants)(nil)

type purgeLocks struct{ held []string }

type purgeLockKey struct{}

func (l *purgeLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	if !exclusive {
		// A dry run reads under the shared lock; it can never delete.
		l.held = append(l.held, key+" (shared)")
		return ctx, func() {}, nil
	}
	l.held = append(l.held, key)
	return context.WithValue(ctx, purgeLockKey{}, key), func() {}, nil
}

// purgeStore keeps rows[connection][table][tenant].
type purgeStore struct {
	rows    map[string]map[string]map[uint]int64
	dropped map[string][]string
	log     []string
}

func (s *purgeStore) SharedConnection() string { return "shared" }
func (s *purgeStore) ModuleRows(_ context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	if connection == "unreachable" || connection == "broken" {
		return nil, errors.New("query failed")
	}
	out := map[string]int64{}
	for _, table := range tables {
		byTenant, held := s.rows[connection][table]
		if !held {
			continue
		}
		for id, count := range byTenant {
			if tenant == 0 || tenant == id {
				out[table] += count
			}
		}
		if tenant != 0 {
			out[table] += 0
		} else if _, ok := out[table]; !ok {
			out[table] = 0
		}
	}
	return out, nil
}
func (s *purgeStore) PurgeModuleRows(ctx context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	scope := kernelscope.From(ctx)
	ok := scope.Tenant != 0
	store, selected := contracts.Store(ctx)
	if !ok || !selected || uint(scope.Tenant) != tenant || store != connection {
		return nil, errors.New("rows deleted outside the organisation's trusted scope")
	}
	if ctx.Value(purgeLockKey{}) != lockKey(tenant) {
		return nil, errors.New("rows deleted without the organisation's lock")
	}
	out := map[string]int64{}
	for _, table := range tables {
		if byTenant, held := s.rows[connection][table]; held {
			out[table] = byTenant[tenant]
			delete(byTenant, tenant)
		}
	}
	s.log = append(s.log, fmt.Sprintf("rows %s %d", connection, tenant))
	return out, nil
}
func (s *purgeStore) DropModuleTables(_ context.Context, connection string, tables, _ []string) ([]string, map[string]int64, error) {
	remaining := map[string]int64{}
	for _, table := range tables {
		for _, count := range s.rows[connection][table] {
			remaining[table] += count
		}
	}
	if len(remaining) > 0 {
		return nil, remaining, nil
	}
	var dropped []string
	for _, table := range tables {
		if _, held := s.rows[connection][table]; held {
			delete(s.rows[connection], table)
			dropped = append(dropped, table)
		}
	}
	s.log = append(s.log, "drop "+connection)
	return dropped, map[string]int64{}, nil
}
func (s *purgeStore) RetainedCopies(context.Context, string) ([]string, error) { return nil, nil }
func (s *purgeStore) Engine(connection string) (string, error) {
	if connection == "unreachable" {
		return "", errors.New("connection refused")
	}
	return "SQLite", nil
}

func purgeFixture() (Purges, *purgeTenants, *purgeLocks, *purgeStore) {
	tenants := &purgeTenants{restores: map[uint]string{}, tenants: []domain.Tenant{
		{ID: 1, Name: "One", Status: domain.StatusActive, Connection: "shared"},
		{ID: 2, Name: "Two", Status: domain.StatusArchived, Connection: "shared"},
		{ID: 3, Name: "Three", Status: domain.StatusActive, Connection: "tdb_three"},
	}}
	store := &purgeStore{dropped: map[string][]string{}, rows: map[string]map[string]map[uint]int64{
		"shared":    {"old_lists": {1: 2, 2: 1}, "old_items": {1: 5, 2: 4}},
		"tdb_three": {"old_lists": {3: 7}, "old_items": {3: 9}},
	}}
	locks := &purgeLocks{}
	return Purges{Tenants: tenants, Locks: locks, Storage: store}, tenants, locks, store
}

var purgeRequest = coretenancy.StorePurge{Module: "old", Tables: []string{"old_lists", "old_items"}, Migrations: []string{"create_old_tables"}}

func TestPurgeInspectCountsWithoutChanging(t *testing.T) {
	purges, _, locks, store := purgeFixture()
	var counted []kernelscope.TenantID
	report, err := purges.Inspect(t.Context(), purgeRequest, func(ctx context.Context, id kernelscope.TenantID) error {
		if scope := kernelscope.From(ctx); !(scope.Tenant != 0) || scope.Tenant != id {
			t.Errorf("organisation %d counted without its scope", id)
		}
		counted = append(counted, id)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(counted, []kernelscope.TenantID{1, 2, 3}) || !slices.Equal(locks.held, []string{"tenant:1 (shared)", "tenant:2 (shared)", "tenant:3 (shared)"}) {
		t.Fatalf("counted %v under %v", counted, locks.held)
	}
	if len(report.Tenants) != 3 || !maps.Equal(report.Tenants[0].Rows, map[string]int64{"old_lists": 2, "old_items": 5}) || !report.Tenants[1].Shared || report.Tenants[2].Shared {
		t.Fatalf("organisations = %+v", report.Tenants)
	}
	if len(report.Stores) != 2 || !maps.Equal(report.Stores[0].Rows, map[string]int64{"old_lists": 3, "old_items": 9}) || report.Stores[1].Connection != "tdb_three" {
		t.Fatalf("stores = %+v", report.Stores)
	}
	if report.Complete || len(store.log) != 0 {
		t.Fatalf("a dry run changed something: complete=%v log=%v", report.Complete, store.log)
	}
}

func TestPurgeWorksOneOrganisationAtATimeThenDrops(t *testing.T) {
	purges, _, locks, store := purgeFixture()
	var visited []kernelscope.TenantID
	report, err := purges.Purge(t.Context(), purgeRequest, func(ctx context.Context, id kernelscope.TenantID) error {
		scope := kernelscope.From(ctx)
		ok := scope.Tenant != 0
		if !ok || scope.Tenant != id || ctx.Value(purgeLockKey{}) != lockKey(uint(id)) {
			t.Errorf("organisation %d cleaned up without its scope and lock", id)
		}
		// The other modules' cleanup runs before the organisation's rows go.
		connection, _ := contracts.Store(ctx)
		if slices.Contains(store.log, fmt.Sprintf("rows %s %d", connection, id)) {
			t.Errorf("organisation %d rows were deleted before its cleanup", id)
		}
		visited = append(visited, id)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Archived organisations are purged too.
	if !slices.Equal(visited, []kernelscope.TenantID{1, 2, 3}) || !slices.Equal(locks.held, []string{"tenant:1", "tenant:2", "tenant:3"}) {
		t.Fatalf("visited %v under %v", visited, locks.held)
	}
	if !report.Complete || report.Tenants[2].Rows["old_items"] != 9 || len(report.Stores[0].Dropped) != 2 || len(report.Stores[1].Dropped) != 2 {
		t.Fatalf("report = %+v", report)
	}
	// Tables are dropped only after every organisation's rows are gone.
	if want := []string{"rows shared 1", "rows shared 2", "rows tdb_three 3", "drop shared", "drop tdb_three"}; !slices.Equal(store.log, want) {
		t.Fatalf("order = %v, want %v", store.log, want)
	}
	// A second run finds nothing and is still complete.
	again, err := purges.Purge(t.Context(), purgeRequest, nil)
	if err != nil || !again.Complete {
		t.Fatalf("second purge = %+v, %v", again, err)
	}
}

func TestPurgeLeavesBlockedAndFailedOrganisationsRecoverable(t *testing.T) {
	purges, tenants, _, store := purgeFixture()
	tenants.tenants[0].PendingConnection = "tdb_target" // a move in flight
	tenants.tenants[0].Status = domain.StatusMoving
	tenants.restores[3] = "restore-operation" // a restore in flight
	report, err := purges.Purge(t.Context(), purgeRequest, func(_ context.Context, id kernelscope.TenantID) error {
		if id != 2 {
			t.Errorf("a blocked organisation %d was cleaned up", id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Complete || !strings.Contains(report.Tenants[0].Blocked, "database move") || !strings.Contains(report.Tenants[2].Blocked, "restore") || report.Tenants[1].Blocked != "" || report.Tenants[0].Failed != nil || report.Tenants[2].Failed != nil {
		t.Fatalf("report = %+v", report.Tenants)
	}
	// Organisation 2's rows went; the blocked ones and every table stayed.
	if store.rows["shared"]["old_items"][1] != 5 || store.rows["tdb_three"]["old_items"][3] != 9 || store.rows["shared"]["old_items"][2] != 0 {
		t.Fatalf("rows after a partly blocked purge: %v", store.rows)
	}
	if _, held := store.rows["shared"]["old_lists"]; !held {
		t.Fatal("a shared table was dropped while a blocked organisation still had rows")
	}
	if slices.Contains(store.log, "drop tdb_three") {
		t.Fatal("the store of a blocked organisation was cleaned up")
	}

	// Once the blocks clear, running it again finishes the purge.
	tenants.tenants[0].PendingConnection, tenants.tenants[0].Status = "", domain.StatusActive
	delete(tenants.restores, 3)
	failed := errors.New("another module's cleanup failed")
	report, err = purges.Purge(t.Context(), purgeRequest, func(_ context.Context, id kernelscope.TenantID) error {
		if id == 3 {
			return failed
		}
		return nil
	})
	if err != nil || report.Complete || !errors.Is(report.Tenants[2].Failed, failed) {
		t.Fatalf("report = %+v, %v", report, err)
	}
	// The failed organisation keeps its rows; the others are done.
	if store.rows["tdb_three"]["old_items"][3] != 9 || len(report.Stores[0].Dropped) != 2 {
		t.Fatalf("rows %v, stores %+v", store.rows, report.Stores)
	}
	report, err = purges.Purge(t.Context(), purgeRequest, nil)
	if err != nil || !report.Complete {
		t.Fatalf("final purge = %+v, %v", report, err)
	}
}

func TestPurgeRefusesATenantScopedCaller(t *testing.T) {
	purges, _, _, _ := purgeFixture()
	scoped := contracts.WithStore(kernelscope.WithTenant(t.Context(), kernelscope.TenantID(1)), "shared")
	if _, err := purges.Purge(scoped, purgeRequest, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("purge from a tenant scope = %v", err)
	}
	if _, err := purges.Inspect(t.Context(), coretenancy.StorePurge{}, nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("purge without a module = %v", err)
	}
}

// Review F6: a store no organisation uses now can still hold the module's
// tables: an emptied isolated database the platform recorded, or a static
// profile organisations moved away from. The purge is not complete, and the
// retired record must stay, until those are dropped too.
func TestPurgeCoversStoresNoOrganisationUsesNow(t *testing.T) {
	purges, _, _, store := purgeFixture()
	store.rows["tdb_emptied"] = map[string]map[uint]int64{"old_lists": {}, "old_items": {}}
	store.rows["legacy"] = map[string]map[uint]int64{"old_lists": {}, "old_items": {99: 3}}
	purges.Recorded = func(context.Context) ([]string, error) { return []string{"tdb_three", "tdb_emptied"}, nil }
	purges.Configured = func() []string { return []string{"shared", "legacy", "unused", "unreachable"} }

	report, err := purges.Inspect(t.Context(), purgeRequest, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, item := range report.Stores {
		names = append(names, item.Connection)
	}
	// "unused" holds nothing and is left out; "unreachable" is named.
	if !slices.Equal(names, []string{"shared", "tdb_three", "tdb_emptied", "legacy"}) || !slices.Equal(report.Uninspected, []string{"unreachable"}) {
		t.Fatalf("stores = %v, uninspected = %v", names, report.Uninspected)
	}

	report, err = purges.Purge(t.Context(), purgeRequest, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The emptied database is cleaned up; the profile that still holds rows
	// of an organisation that no longer exists keeps the purge incomplete.
	if _, held := store.rows["tdb_emptied"]["old_lists"]; held || !slices.Contains(store.log, "drop tdb_emptied") {
		t.Fatalf("an unused store kept the module's tables: %v", store.log)
	}
	if report.Complete || store.rows["legacy"]["old_items"][99] != 3 {
		t.Fatalf("the purge was reported complete while a store still holds rows: %+v", report.Stores)
	}
	delete(store.rows["legacy"]["old_items"], 99)
	// Recheck 3: a candidate store that could not be opened may still hold
	// the tables. It keeps the purge incomplete until the operator says it
	// holds nothing.
	if report, err = purges.Purge(t.Context(), purgeRequest, nil); err != nil || report.Complete || !slices.Equal(report.Uninspected, []string{"unreachable"}) {
		t.Fatalf("an unopened store did not block completion: %+v, %v", report, err)
	}
	// Acknowledging another store does not cover this one.
	acknowledged := purgeRequest
	acknowledged.AcceptUninspected = []string{"elsewhere"}
	if report, err = purges.Purge(t.Context(), acknowledged, nil); err != nil || report.Complete {
		t.Fatalf("an acknowledgement covered a store it did not name: %+v, %v", report, err)
	}
	acknowledged.AcceptUninspected = []string{"unreachable"}
	if report, err = purges.Purge(t.Context(), acknowledged, nil); err != nil || !report.Complete {
		t.Fatalf("final purge = %+v, %v", report, err)
	}
	// A store that opens and then fails is a failed store. No
	// acknowledgement completes the purge over it.
	purges.Configured = func() []string { return []string{"broken"} }
	acknowledged.AcceptUninspected = []string{"broken", "unreachable"}
	report, err = purges.Purge(t.Context(), acknowledged, nil)
	if err != nil || report.Complete || len(report.Uninspected) != 0 {
		t.Fatalf("a reachable store whose query failed was acknowledged away: %+v, %v", report, err)
	}
	failed := false
	for _, item := range report.Stores {
		failed = failed || item.Connection == "broken" && item.Failed != nil
	}
	if !failed {
		t.Fatalf("the failing store was not reported as failed: %+v", report.Stores)
	}
	// The registry of recorded databases must be readable.
	purges.Recorded = func(context.Context) ([]string, error) { return nil, errors.New("landlord unavailable") }
	if _, err := purges.Purge(t.Context(), purgeRequest, nil); err == nil {
		t.Fatal("a purge ignored an unreadable database registry")
	}
}

// The two ends of an unfinished move are left alone, even when recorded.
func TestPurgeLeavesTheStoresOfABlockedOrganisation(t *testing.T) {
	purges, tenants, _, store := purgeFixture()
	tenants.tenants[2].CleanupConnection = "tdb_prior"
	store.rows["tdb_prior"] = map[string]map[uint]int64{"old_lists": {}, "old_items": {}}
	purges.Recorded = func(context.Context) ([]string, error) { return []string{"tdb_three", "tdb_prior"}, nil }
	report, err := purges.Purge(t.Context(), purgeRequest, nil)
	if err != nil || report.Complete {
		t.Fatalf("report = %+v, %v", report, err)
	}
	if slices.Contains(store.log, "drop tdb_prior") || slices.Contains(store.log, "drop tdb_three") {
		t.Fatalf("a store of an organisation with an unfinished move was cleaned up: %v", store.log)
	}
}
