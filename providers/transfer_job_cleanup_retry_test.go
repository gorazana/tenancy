package providers

import (
	"errors"
	"slices"
	"testing"

	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

// Both old Once entry points used to accept an active destination as complete
// while the owner still had an unfinished cleanup journal. This uses the real
// SQL journal fixture and the registered typed handler, including permission.
func TestTransferHandlerRetriesPersistedCleanupWithoutRecopying(t *testing.T) {
	for _, entry := range []string{"resume", "move"} {
		t.Run(entry, func(t *testing.T) {
			app, r := transferJobApp(t)
			allowTransfer(t, app, &transferGrants{allow: true}, nil)
			journal, storage, locks, databases := transferStorageFixture(t)
			app.Instance(DatabasesBinding, databases)
			failure := errors.New("private cleanup record unavailable")
			journal.fail["clear"] = failure
			handle := registeredTransfer(t, r)
			payload := usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}
			if err := handle(transferActor(t), payload); !errors.Is(err, failure) {
				t.Fatalf("cleanup write failure = %v", err)
			}
			state := transferState(t, journal)
			if state.Status != domain.StatusActive || state.Connection != "isolated" || state.PendingConnection != "" || state.CleanupConnection != "shared" || state.Version != 2 {
				t.Fatalf("missing retry marker before retry: %+v", state)
			}
			delete(journal.fail, "clear")
			if entry == "move" {
				// A replay of a dropdown request resumes the existing journal;
				// it must not try to provision another isolated database.
				payload = usecases.TransferPayload{Tenant: 7, Destination: "new", From: "shared"}
			}
			if err := handle(transferActor(t), payload); err != nil {
				t.Fatal(err)
			}
			state = transferState(t, journal)
			if state.Status != domain.StatusActive || state.Connection != "isolated" || state.PendingConnection != "" || state.CleanupConnection != "" || state.Version != 2 {
				t.Fatalf("successful retry left its persisted cleanup marker: %+v", state)
			}
			if storage.copies != 1 || storage.cleanups != 2 || !slices.Equal(journal.writes, []string{"start", "cutover", "clear", "clear"}) || locks.held != 0 || locks.acquired != 2 {
				t.Fatalf("cleanup retry copied, cut over or retained a lock: writes=%v, storage=%+v, locks=%+v", journal.writes, storage, locks)
			}
			assertTransferNeighbour(t, journal, storage)
		})
	}
}
