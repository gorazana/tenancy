package providers

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	contractsfoundation "github.com/goravel/framework/contracts/foundation"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/usecases"
)

func TestTransferJobRetainsItsExecutionPolicy(t *testing.T) {
	_, r := transferJobApp(t)
	definition, found := jobs.Jobs.Get(r, usecases.TransferJob)
	if !found || definition.Name != usecases.TransferJob || definition.Timeout != 6*time.Hour || definition.MaxAttempts != 3 || definition.Backoff != time.Minute || !definition.Unique {
		t.Fatalf("transfer execution policy changed: %#v", definition)
	}
	_ = registeredTransfer(t, r)
	if len(jobs.Jobs.ByOwner(r, "tenancy")) != 1 {
		t.Fatal("transfer has duplicate or foreign declarations")
	}
}

func TestTransferPermissionPrecedesEveryDatabaseResolution(t *testing.T) {
	for _, name := range []string{"missing actor", "zero user", "tenant actor", "denied grant"} {
		t.Run(name, func(t *testing.T) {
			app, r := transferJobApp(t)
			grants := &transferGrants{allow: name != "denied grant"}
			allowTransfer(t, app, grants)
			ctx := transferActor(t)
			wantChecks := 1
			switch name {
			case "missing actor":
				ctx = t.Context()
				wantChecks = 0
			case "zero user":
				ctx = scope.WithActor(t.Context(), scope.Actor{Kind: scope.User})
				wantChecks = 0
			case "tenant actor":
				ctx = scope.WithTenant(ctx, 7)
			}
			resolutions := 0
			app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) {
				resolutions++
				return nil, errors.New("private database factory")
			})
			err := registeredTransfer(t, r)(ctx, usecases.TransferPayload{Tenant: 7, Connection: "isolated"})
			if errs.KindOf(err) != errs.Forbidden || !errs.Is(err, "tenancy.transfer.permission_revoked") || resolutions != 0 || grants.calls != wantChecks {
				t.Fatalf("permission rejection reached storage or lost classification: %v, resolutions=%d, checks=%d", err, resolutions, grants.calls)
			}
		})
	}
}

func TestTransferSystemSkipsPermissionChecker(t *testing.T) {
	app, r := transferJobApp(t)
	grants := &transferGrants{err: errors.New("must not be called")}
	allowTransfer(t, app, grants)
	journal, store, _, databases := transferStorageFixture(t)
	app.Instance(DatabasesBinding, databases)
	ctx := scope.WithActor(t.Context(), scope.Actor{Kind: scope.System})
	if err := registeredTransfer(t, r)(ctx, usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}); err != nil {
		t.Fatal(err)
	}
	if grants.calls != 0 || store.copies != 1 || transferState(t, journal).Connection != "isolated" {
		t.Fatal("system work did not bypass only the permission recheck")
	}
}

func TestTransferReturnsPermissionFailureUnchanged(t *testing.T) {
	private := errors.New("private permission storage")
	typed := errs.Wrap(private, errs.Unavailable, "sample.permission_unavailable")
	wrapped := fmt.Errorf("private permission wrapper: %w", typed)
	for _, failure := range []error{private, typed, wrapped, context.Canceled} {
		app, r := transferJobApp(t)
		grants := &transferGrants{allow: true, err: failure}
		allowTransfer(t, app, grants)
		resolutions := 0
		app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) {
			resolutions++
			return nil, nil
		})
		got := registeredTransfer(t, r)(transferActor(t), usecases.TransferPayload{Tenant: 7})
		if got != failure || resolutions != 0 || grants.calls != 1 {
			t.Fatalf("checker failure changed or reached storage: %v, %d", got, resolutions)
		}
	}
}

// The runner restores the job's actor in scope; security.permissions answers
// for it directly, without an HTTP request or the Gate.
func TestTransferRestoredActorIsCheckedThroughSecurityPermissions(t *testing.T) {
	app, r := transferJobApp(t)
	grants := &transferGrants{allow: true}
	allowTransfer(t, app, grants)
	journal, store, _, databases := transferStorageFixture(t)
	app.Instance(DatabasesBinding, databases)
	if err := registeredTransfer(t, r)(transferActor(t), usecases.TransferPayload{Tenant: 7, Connection: "isolated", From: "shared"}); err != nil {
		t.Fatal(err)
	}
	if grants.calls != 1 || store.copies != 1 || transferState(t, journal).Connection != "isolated" {
		t.Fatal("restored actor failed direct permission check")
	}
}
