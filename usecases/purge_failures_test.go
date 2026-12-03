package usecases

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/domain"
)

type purgePrivateFailure struct{ detail string }

func (e *purgePrivateFailure) Error() string { return e.detail }

func TestPurgePlainCallbackFailureKeepsPrivateChain(t *testing.T) {
	for _, apply := range []bool{false, true} {
		t.Run(fmt.Sprintf("apply=%v", apply), func(t *testing.T) {
			purges, _, _, store := purgeFixture()
			cause := &purgePrivateFailure{detail: "private driver address"}
			original := fmt.Errorf("private callback wrapper: %w", cause)
			run := purges.Inspect
			if apply {
				run = purges.Purge
			}
			report, err := run(t.Context(), purgeRequest, func(_ context.Context, tenant kernelscope.TenantID) error {
				if tenant == 3 {
					return original
				}
				return nil
			})
			if err != nil || report.Complete || len(report.Tenants) != 3 {
				t.Fatalf("report=%+v, err=%v", report, err)
			}
			entry := report.Tenants[2]
			if entry.Tenant != 3 || entry.Blocked != "" || entry.Failed == nil || entry.Failed.Kind != errs.Internal || entry.Failed.Code != "tenancy.purge.tenant_failed" {
				t.Fatalf("callback failure classification=%+v", entry)
			}
			var driver *purgePrivateFailure
			if !errors.Is(entry.Failed, original) || !errors.Is(entry.Failed, cause) || !errors.As(entry.Failed, &driver) || driver != cause {
				t.Fatalf("callback failure lost its complete cause chain: %v", entry.Failed)
			}
			if strings.Contains(entry.Failed.Error(), "private") || store.rows["tdb_three"]["old_items"][3] != 9 || slices.Contains(store.log, "drop tdb_three") {
				t.Fatalf("failed tenant leaked details or lost data: failure=%v, rows=%v, log=%v", entry.Failed, store.rows, store.log)
			}
		})
	}
}

func TestPurgeTypedCallbackFailureKeepsOriginal(t *testing.T) {
	for _, apply := range []bool{false, true} {
		t.Run(fmt.Sprintf("apply=%v", apply), func(t *testing.T) {
			purges, _, _, store := purgeFixture()
			cause := &purgePrivateFailure{detail: "private classified callback cause"}
			original := errs.Wrap(cause, errs.Unavailable, "tenancy.cleanup.unavailable")
			run := purges.Inspect
			if apply {
				run = purges.Purge
			}
			report, err := run(t.Context(), purgeRequest, func(_ context.Context, tenant kernelscope.TenantID) error {
				if tenant == 3 {
					return original
				}
				return nil
			})
			if err != nil || report.Complete || len(report.Tenants) != 3 {
				t.Fatalf("report=%+v, err=%v", report, err)
			}
			failed := report.Tenants[2].Failed
			if failed != original || failed.Code != "tenancy.cleanup.unavailable" || !errors.Is(failed, cause) {
				t.Fatalf("typed callback failure was replaced: got=%v, want=%v", failed, original)
			}
			if store.rows["tdb_three"]["old_items"][3] != 9 || slices.Contains(store.log, "drop tdb_three") {
				t.Fatalf("failed tenant lost data: rows=%v, log=%v", store.rows, store.log)
			}
		})
	}
}

func TestPurgeProtectedStoreIsNotDroppedWhenEmpty(t *testing.T) {
	for _, reason := range []string{"placement block", "callback failure"} {
		t.Run(reason, func(t *testing.T) {
			purges, tenants, _, store := purgeFixture()
			// Tenant 2 also uses this store and succeeds. Its success must not
			// permit dropping an empty store that tenant 1 still protects.
			store.rows["shared"] = map[string]map[uint]int64{"old_lists": {}, "old_items": {}}
			if reason == "placement block" {
				tenants.tenants[0].Status = domain.StatusMoving
				tenants.tenants[0].PendingConnection = "tdb_target"
			}
			failure := errors.New("private cleanup failure")
			var attempted []kernelscope.TenantID
			report, err := purges.Purge(t.Context(), purgeRequest, func(_ context.Context, tenant kernelscope.TenantID) error {
				attempted = append(attempted, tenant)
				if tenant == 1 {
					return failure
				}
				return nil
			})
			if err != nil || report.Complete || len(report.Tenants) != 3 {
				t.Fatalf("report=%+v, err=%v", report, err)
			}
			first := report.Tenants[0]
			if reason == "placement block" {
				if first.Blocked == "" || first.Failed != nil || !slices.Equal(attempted, []kernelscope.TenantID{2, 3}) {
					t.Fatalf("unattempted placement block became an error or ran cleanup: tenant=%+v, attempted=%v", first, attempted)
				}
			} else if first.Blocked != "" || !errors.Is(first.Failed, failure) || !slices.Equal(attempted, []kernelscope.TenantID{1, 2, 3}) {
				t.Fatalf("callback failure became a placement block: tenant=%+v, attempted=%v", first, attempted)
			}
			for _, table := range purgeRequest.Tables {
				if _, kept := store.rows["shared"][table]; !kept {
					t.Fatalf("protected empty table %q was dropped", table)
				}
			}
			if slices.Contains(store.log, "drop shared") || !slices.Contains(store.log, "drop tdb_three") {
				t.Fatalf("protected store was touched or another tenant could not finish: %v", store.log)
			}
			if len(report.Stores) != 2 || report.Stores[0].Connection != "shared" || len(report.Stores[0].Rows) != 2 || len(report.Stores[0].Dropped) != 0 {
				t.Fatalf("protected empty store was not reported accurately: %+v", report.Stores)
			}
			// Clearing the placement block or the callback failure permits a
			// later run to drop the same empty tables and finish.
			tenants.tenants[0].Status = domain.StatusActive
			tenants.tenants[0].PendingConnection = ""
			retry, err := purges.Purge(t.Context(), purgeRequest, nil)
			if err != nil || !retry.Complete || len(store.rows["shared"]) != 0 {
				t.Fatalf("protected store was not recoverable: report=%+v, err=%v, rows=%v", retry, err, store.rows)
			}
		})
	}
}

type purgeChangedPlacement struct {
	*purgeTenants
	fresh map[uint]domain.Tenant
}

func (r *purgeChangedPlacement) Get(ctx context.Context, id uint) (*domain.Tenant, error) {
	if tenant, exists := r.fresh[id]; exists {
		return &tenant, nil
	}
	return r.purgeTenants.Get(ctx, id)
}

func TestPurgeProtectsNewPlacementsReadUnderTheLock(t *testing.T) {
	for _, change := range []string{"pending", "cleanup"} {
		t.Run(change, func(t *testing.T) {
			purges, tenants, _, store := purgeFixture()
			fresh := tenants.tenants[0]
			if change == "pending" {
				fresh.Status = domain.StatusMoving
				fresh.PendingConnection = "tdb_changed"
			} else {
				fresh.CleanupConnection = "tdb_changed"
			}
			// List still returns the earlier active/shared placement. A move
			// changed it before Get ran under the exclusive operation lock.
			repository := &purgeChangedPlacement{purgeTenants: tenants, fresh: map[uint]domain.Tenant{1: fresh}}
			purges.Tenants = repository
			store.rows["tdb_changed"] = map[string]map[uint]int64{"old_lists": {}, "old_items": {}}
			purges.Recorded = func(context.Context) ([]string, error) { return []string{"tdb_changed"}, nil }
			report, err := purges.Purge(t.Context(), purgeRequest, func(_ context.Context, tenant kernelscope.TenantID) error {
				if tenant == 1 {
					t.Error("fresh blocked placement ran its cleanup")
				}
				return nil
			})
			if err != nil || report.Complete || len(report.Tenants) != 3 || report.Tenants[0].Blocked == "" || report.Tenants[0].Failed != nil {
				t.Fatalf("fresh placement was not blocked: report=%+v, err=%v", report, err)
			}
			if slices.Contains(store.log, "drop tdb_changed") || len(store.rows["tdb_changed"]) != 2 {
				t.Fatalf("a fresh protected placement was rediscovered and dropped: log=%v, rows=%v", store.log, store.rows)
			}
			if !slices.Contains(store.log, "drop tdb_three") || store.rows["shared"]["old_items"][1] != 5 {
				t.Fatalf("partial progress or blocked rows were lost: log=%v, rows=%v", store.log, store.rows)
			}
			delete(repository.fresh, 1)
			retry, err := purges.Purge(t.Context(), purgeRequest, nil)
			if err != nil || !retry.Complete || len(store.rows["tdb_changed"]) != 0 || !slices.Contains(store.log, "drop tdb_changed") {
				t.Fatalf("resolved placement could not be purged on retry: report=%+v, err=%v, log=%v", retry, err, store.log)
			}
		})
	}
}

func TestPurgeUninspectedStoreRequiresNamedAcknowledgement(t *testing.T) {
	for _, test := range []struct {
		name         string
		acknowledged []string
	}{
		{name: "nil"},
		{name: "empty", acknowledged: []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			purges, _, _, _ := purgeFixture()
			purges.Configured = func() []string { return []string{"unreachable"} }
			request := purgeRequest
			request.AcceptUninspected = test.acknowledged
			report, err := purges.Purge(t.Context(), request, nil)
			if err != nil || report.Complete || !slices.Equal(report.Uninspected, []string{"unreachable"}) {
				t.Fatalf("unnamed store was acknowledged: report=%+v, err=%v", report, err)
			}
			for _, tenant := range report.Tenants {
				if tenant.Blocked != "" || tenant.Failed != nil {
					t.Fatalf("unrelated tenant failure masks the acknowledgement control: %+v", tenant)
				}
			}
			for _, store := range report.Stores {
				if store.Failed != nil || len(store.Rows) != 0 {
					t.Fatalf("unrelated remaining store masks the acknowledgement control: %+v", store)
				}
			}
		})
	}
}

type purgeErrorStore struct {
	*purgeStore
	count  error
	drop   error
	copies error
}

func (s *purgeErrorStore) ModuleRows(ctx context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	if connection == "tdb_three" && tenant == 0 && s.count != nil {
		return nil, s.count
	}
	return s.purgeStore.ModuleRows(ctx, connection, tenant, tables)
}

func (s *purgeErrorStore) DropModuleTables(ctx context.Context, connection string, tables, migrations []string) ([]string, map[string]int64, error) {
	if connection == "tdb_three" && s.drop != nil {
		return nil, nil, s.drop
	}
	return s.purgeStore.DropModuleTables(ctx, connection, tables, migrations)
}

func (s *purgeErrorStore) RetainedCopies(ctx context.Context, connection string) ([]string, error) {
	if connection == "tdb_three" && s.copies != nil {
		return nil, s.copies
	}
	return s.purgeStore.RetainedCopies(ctx, connection)
}

func TestPurgeStoreFailuresKeepCausesAndCannotBeAcknowledged(t *testing.T) {
	plain := &purgePrivateFailure{detail: "private store count cause"}
	typedCause := &purgePrivateFailure{detail: "private store drop cause"}
	typed := errs.Wrap(typedCause, errs.Unavailable, "tenancy.store.unavailable")
	copies := &purgePrivateFailure{detail: "private retained-copy cause"}
	for _, test := range []struct {
		name                string
		count, drop, copies error
		unchanged           *errs.Error
		causes              []error
	}{
		{name: "plain count", count: plain, causes: []error{plain}},
		{name: "typed count", count: typed, unchanged: typed, causes: []error{typed, typedCause}},
		{name: "typed drop", drop: typed, unchanged: typed, causes: []error{typed, typedCause}},
		{name: "joined failures", count: plain, drop: typed, copies: copies, causes: []error{plain, typed, typedCause, copies}},
	} {
		t.Run(test.name, func(t *testing.T) {
			purges, _, _, store := purgeFixture()
			purges.Storage = &purgeErrorStore{purgeStore: store, count: test.count, drop: test.drop, copies: test.copies}
			request := purgeRequest
			request.AcceptUninspected = []string{"tdb_three"}
			report, err := purges.Purge(t.Context(), request, nil)
			if err != nil || report.Complete || len(report.Uninspected) != 0 {
				t.Fatalf("failed opened store was acknowledged: report=%+v, err=%v", report, err)
			}
			var failed *errs.Error
			for _, entry := range report.Stores {
				if entry.Connection == "tdb_three" {
					failed = entry.Failed
				}
			}
			if failed == nil {
				t.Fatalf("store failure is missing: %+v", report.Stores)
			}
			if test.unchanged != nil {
				if failed != test.unchanged {
					t.Fatalf("direct classified store failure was replaced: %v", failed)
				}
			} else if failed.Kind != errs.Internal || failed.Code != "tenancy.purge.store_failed" {
				t.Fatalf("unclassified store failure has the wrong code: %v", failed)
			}
			for _, cause := range test.causes {
				if !errors.Is(failed, cause) {
					t.Fatalf("store failure lost a joined cause: got=%v, cause=%v", failed, cause)
				}
			}
			var driver *purgePrivateFailure
			if !errors.As(failed, &driver) || strings.Contains(failed.Error(), "private") {
				t.Fatalf("store failure lost its private typed cause or exposed it: %v", failed)
			}
		})
	}
}
