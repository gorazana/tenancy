package providers

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	contractsfoundation "github.com/goravel/framework/contracts/foundation"

	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

func TestTransferHandlerUsesItsApplicationsGateAndDatabase(t *testing.T) {
	first, firstRegistry := transferJobApp(t)
	second, secondRegistry := transferJobApp(t)
	firstGrants, secondGrants := &transferGrants{allow: true}, &transferGrants{}
	allowTransfer(t, first, firstGrants, nil)
	allowTransfer(t, second, secondGrants, nil)
	journal, storage, _, databases := transferStorageFixture(t)
	first.Instance(DatabasesBinding, databases)
	secondReads := 0
	second.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) {
		secondReads++
		return nil, errors.New("private other application")
	})
	payload := usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}
	if err := registeredTransfer(t, firstRegistry)(transferActor(t), payload); err != nil {
		t.Fatal(err)
	}
	if err := registeredTransfer(t, secondRegistry)(transferActor(t), payload); errs.KindOf(err) != errs.Forbidden {
		t.Fatalf("another application's grants were adopted: %v", err)
	}
	if firstGrants.calls != 1 || secondGrants.calls != 1 || secondReads != 0 || storage.copies != 1 || transferState(t, journal).Connection != "isolated" {
		t.Fatalf("handler crossed application dependencies: first=%d second=%d resolutions=%d copies=%d", firstGrants.calls, secondGrants.calls, secondReads, storage.copies)
	}
	firstGrants.allow = false
	if err := registeredTransfer(t, firstRegistry)(transferActor(t), usecases.TransferPayload{Tenant: 7, Destination: "shared", From: "isolated"}); errs.KindOf(err) != errs.Forbidden {
		t.Fatalf("the handler reused an earlier allowed grant after revocation: %v", err)
	}
	if firstGrants.calls != 2 || storage.copies != 1 || transferState(t, journal).Connection != "isolated" {
		t.Fatal("revocation changed the tenant or skipped the fresh permission check")
	}
	assertTransferNeighbour(t, journal, storage)
}

func TestTransferRejectsUnknownDestinationWithoutChangingJournal(t *testing.T) {
	for _, payload := range []usecases.TransferPayload{
		{Tenant: 7, Destination: "elsewhere", From: "shared"},
		{Tenant: 7, Connection: "another-tenants-database", From: "shared"},
	} {
		t.Run(payload.Destination+payload.Connection, func(t *testing.T) {
			app, r := transferJobApp(t)
			allowTransfer(t, app, &transferGrants{allow: true}, nil)
			journal, storage, locks, databases := transferStorageFixture(t)
			app.Instance(DatabasesBinding, databases)
			err := registeredTransfer(t, r)(transferActor(t), payload)
			state := transferState(t, journal)
			if !errors.Is(err, usecases.ErrUnknownDestination) || errs.KindOf(err) != errs.Invalid || !errs.Is(err, "tenancy.transfer.invalid_destination") || len(journal.writes) != 0 || storage.copies != 0 || locks.acquired != 0 || state.Connection != "shared" || state.Status != domain.StatusActive {
				t.Fatalf("unknown destination changed state or lost permanent classification: %v, %+v", err, state)
			}
			assertTransferNeighbour(t, journal, storage)
		})
	}
}

func TestTransferDatabaseResolutionFailuresRetainCompleteCauses(t *testing.T) {
	private := errors.New("private database factory detail")
	wrapped := fmt.Errorf("private factory wrapper: %w", errs.Wrap(private, errs.Unavailable, "sample.database_unavailable"))
	for _, name := range []string{"missing", "wrong type", "typed nil", "failure", "panic"} {
		t.Run(name, func(t *testing.T) {
			app, r := transferJobApp(t)
			allowTransfer(t, app, &transferGrants{allow: true}, nil)
			var want error
			switch name {
			case "wrong type":
				app.Instance(DatabasesBinding, "private value")
			case "typed nil":
				var nilDatabases *usecases.Databases
				app.Instance(DatabasesBinding, nilDatabases)
			case "failure":
				want = wrapped
				app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) { return nil, wrapped })
			case "panic":
				want = wrapped
				app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) { panic(wrapped) })
			}
			err := registeredTransfer(t, r)(transferActor(t), usecases.TransferPayload{Tenant: 7})
			var typed *errs.Error
			if !errors.As(err, &typed) || errs.KindOf(err) != errs.Unavailable || want != nil && (!errors.Is(err, want) || !errors.Is(err, private)) || strings.Contains(err.Error(), "private") {
				t.Fatalf("unavailable dependency was accepted, lost its cause or leaked: %v", err)
			}
		})
	}
}

func TestTransferPreservesDirectTypedRequestFailureIdentity(t *testing.T) {
	app, r := transferJobApp(t)
	// The direct typed-error identity is part of the runtime boundary contract.
	failure := errs.New(errs.Unavailable, "sample.marked_failure", "")
	grants := &transferGrants{allow: true, err: failure}
	allowTransfer(t, app, grants, nil)
	if got := registeredTransfer(t, r)(transferActor(t), usecases.TransferPayload{Tenant: 7}); got != failure {
		t.Fatalf("direct typed permission failure was replaced: %v", got)
	}
}
