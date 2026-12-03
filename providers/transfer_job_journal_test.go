package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

func TestTransferRegisteredHandlerPersistsOwnerJournalAndReturnsNil(t *testing.T) {
	app, r := transferJobApp(t)
	allowTransfer(t, app, &transferGrants{allow: true}, nil)
	journal, storage, locks, databases := transferStorageFixture(t)
	app.Instance(DatabasesBinding, databases)
	handle := registeredTransfer(t, r)
	payload := usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}
	for range 2 {
		if err := handle(transferActor(t), payload); err != nil {
			t.Fatalf("successful transfer returned %v (%T)", err, err)
		}
	}
	state := transferState(t, journal)
	if state.Status != domain.StatusActive || state.Connection != "isolated" || state.PendingConnection != "" || state.CleanupConnection != "" || state.Version != 2 || !slices.Equal(journal.writes, []string{"start", "cutover", "clear"}) {
		t.Fatalf("completed owner journal changed: %+v, writes=%v", state, journal.writes)
	}
	if storage.copies != 1 || storage.cleanups != 1 || len(storage.rows["shared"][7]) != 0 || !slices.Equal(storage.rows["isolated"][7], []int{11, 12, 13}) || !storage.contextOK || locks.held != 0 || locks.acquired != 1 {
		t.Fatalf("unsafe or repeated transfer: storage=%+v, locks=%+v", storage, locks)
	}
	assertTransferNeighbour(t, journal, storage)
}

func TestTransferJournalWriteFailuresReturnCauseAndRetainActualState(t *testing.T) {
	for _, name := range []string{"start", "cutover", "clear"} {
		t.Run(name, func(t *testing.T) {
			app, r := transferJobApp(t)
			allowTransfer(t, app, &transferGrants{allow: true}, nil)
			journal, storage, locks, databases := transferStorageFixture(t)
			app.Instance(DatabasesBinding, databases)
			cause := errors.New("private journal write detail")
			wrapped := fmt.Errorf("private journal wrapper: %w", cause)
			journal.fail[name] = wrapped
			err := registeredTransfer(t, r)(transferActor(t), usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"})
			var typed *errs.Error
			if !errors.As(err, &typed) || !errors.Is(err, wrapped) || !errors.Is(err, cause) || strings.Contains(err.Error(), "private") {
				t.Fatalf("journal write failure was lost or leaked: %v", err)
			}
			state := transferState(t, journal)
			switch name {
			case "start":
				if state.Status != domain.StatusActive || state.Connection != "shared" || state.PendingConnection != "" || state.CleanupConnection != "" || state.Version != 1 || storage.copies != 0 || storage.cleanups != 0 {
					t.Fatalf("failed start changed storage: %+v, %+v", state, storage)
				}
			case "cutover":
				if state.Status != domain.StatusMoving || state.Connection != "shared" || state.PendingConnection != "isolated" || state.CleanupConnection != "" || state.Version != 1 || storage.copies != 1 || storage.cleanups != 0 || !slices.Equal(storage.rows["shared"][7], []int{11, 12, 13}) {
					t.Fatalf("failed cutover lost source or retry state: %+v, %+v", state, storage)
				}
			case "clear":
				if state.Status != domain.StatusActive || state.Connection != "isolated" || state.PendingConnection != "" || state.CleanupConnection != "shared" || state.Version != 2 || storage.copies != 1 || storage.cleanups != 1 || !slices.Equal(storage.rows["isolated"][7], []int{11, 12, 13}) {
					t.Fatalf("failed cleanup record lost completed destination or retry marker: %+v, %+v", state, storage)
				}
			}
			if locks.held != 0 {
				t.Fatal("failed journal write retained the exclusive lock")
			}
			assertTransferNeighbour(t, journal, storage)
		})
	}
}

func TestTransferCopyFailureResumesWithoutCrossingTenant(t *testing.T) {
	app, r := transferJobApp(t)
	allowTransfer(t, app, &transferGrants{allow: true}, nil)
	journal, storage, locks, databases := transferStorageFixture(t)
	app.Instance(DatabasesBinding, databases)
	storage.copyErr = errors.New("private interrupted copy")
	handle := registeredTransfer(t, r)
	payload := usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}
	if err := handle(transferActor(t), payload); !errors.Is(err, storage.copyErr) || strings.Contains(err.Error(), "private") {
		t.Fatalf("copy failure was lost or leaked: %v", err)
	}
	state := transferState(t, journal)
	if state.Status != domain.StatusMoving || state.Connection != "shared" || state.PendingConnection != "isolated" || storage.cleanups != 0 || !slices.Equal(storage.rows["shared"][7], []int{11, 12, 13}) || locks.held != 0 {
		t.Fatalf("copy failure lost source or retry state: %+v, %+v", state, storage)
	}
	storage.copyErr = nil
	if err := handle(transferActor(t), payload); err != nil {
		t.Fatal(err)
	}
	state = transferState(t, journal)
	if state.Status != domain.StatusActive || state.Connection != "isolated" || state.PendingConnection != "" || state.CleanupConnection != "" || state.Version != 2 || !slices.Equal(storage.resumes, []bool{false, true}) || !slices.Equal(journal.writes, []string{"start", "cutover", "clear"}) {
		t.Fatalf("resume repeated or lost journal work: %+v, %+v", state, storage)
	}
	assertTransferNeighbour(t, journal, storage)
}

func TestTransferCancellationDuringCopyKeepsCauseAndSource(t *testing.T) {
	app, r := transferJobApp(t)
	allowTransfer(t, app, &transferGrants{allow: true}, nil)
	journal, storage, locks, databases := transferStorageFixture(t)
	app.Instance(DatabasesBinding, databases)
	ctx, cancel := context.WithCancel(transferActor(t))
	defer cancel()
	storage.copyHook = func(ctx context.Context) error { cancel(); return ctx.Err() }
	err := registeredTransfer(t, r)(ctx, usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"})
	state := transferState(t, journal)
	if !errors.Is(err, context.Canceled) || errs.KindOf(err) != errs.Timeout || state.Status != domain.StatusMoving || state.Connection != "shared" || state.PendingConnection != "isolated" || storage.cleanups != 0 || locks.held != 0 {
		t.Fatalf("cancelled copy lost its cause or source: %v, %+v", err, state)
	}
	assertTransferNeighbour(t, journal, storage)
}
