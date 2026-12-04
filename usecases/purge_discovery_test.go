package usecases

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gorazana/core/kernel/errs"
)

// A configured store may open successfully and fail only its first table
// inspection. A later successful read must not erase that failed inspection.
type purgeDiscoveryFailure struct {
	*purgeStore
	failure error
	reads   int
}

func (s *purgeDiscoveryFailure) ModuleRows(ctx context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	if connection == "unused" {
		s.reads++
		if s.reads == 1 {
			return nil, s.failure
		}
	}
	return s.purgeStore.ModuleRows(ctx, connection, tenant, tables)
}

func TestPurgeKeepsConfiguredStoreDiscoveryFailure(t *testing.T) {
	for _, apply := range []bool{false, true} {
		for _, classified := range []bool{false, true} {
			t.Run(fmt.Sprintf("apply=%v/classified=%v", apply, classified), func(t *testing.T) {
				purges, _, _, store := purgeFixture()
				cause := &purgePrivateFailure{detail: "private configured-store discovery cause"}
				var failure error = fmt.Errorf("private discovery wrapper: %w", cause)
				if classified {
					failure = errs.Wrap(cause, errs.Unavailable, "tenancy.store.unavailable")
				}
				physical := &purgeDiscoveryFailure{purgeStore: store, failure: failure}
				purges.Storage = physical
				purges.Configured = func() []string { return []string{"unused"} }
				request := purgeRequest
				request.AcceptUninspected = []string{"unused"}
				run := purges.Inspect
				if apply {
					run = purges.Purge
				}
				report, err := run(t.Context(), request, nil)
				if err != nil || report.Complete || len(report.Uninspected) != 0 {
					t.Fatalf("an opened store's failed discovery was acknowledged or forgotten: report=%+v, err=%v", report, err)
				}
				var failed *errs.Error
				for _, entry := range report.Stores {
					if entry.Connection == "unused" {
						failed = entry.Failed
					}
				}
				if failed == nil || !errors.Is(failed, failure) || !errors.Is(failed, cause) {
					t.Fatalf("configured-store discovery lost its cause: failed=%v, stores=%+v", failed, report.Stores)
				}
				if classified {
					if failed != failure {
						t.Fatalf("classified discovery failure was replaced: %v", failed)
					}
				} else if failed.Kind != errs.Internal || failed.Code != "tenancy.purge.store_failed" {
					t.Fatalf("plain discovery failure has the wrong classification: %v", failed)
				}
				if strings.Contains(failed.Error(), "private") || slices.Contains(store.log, "drop unused") {
					t.Fatalf("failed discovery exposed details or allowed store mutation: failed=%v, log=%v", failed, store.log)
				}
				if apply && !slices.Contains(store.log, "drop tdb_three") {
					t.Fatalf("another store could not finish after discovery failed: %v", store.log)
				}
				retry, err := purges.Purge(t.Context(), request, nil)
				if err != nil || !retry.Complete {
					t.Fatalf("a later successful discovery could not finish: report=%+v, err=%v", retry, err)
				}
			})
		}
	}
}
