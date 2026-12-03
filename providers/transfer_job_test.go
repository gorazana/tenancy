package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	frameworkaccess "github.com/goravel/framework/auth/access"
	contractsaccess "github.com/goravel/framework/contracts/auth/access"
	"github.com/goravel/framework/contracts/binding"
	contractsfoundation "github.com/goravel/framework/contracts/foundation"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/domain"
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
	for _, name := range []string{"missing actor", "tenant actor", "denied grant", "Gate Before denial"} {
		t.Run(name, func(t *testing.T) {
			app, r := transferJobApp(t)
			grants := &transferGrants{allow: name != "denied grant"}
			allowTransfer(t, app, grants, func(context.Context, string, map[string]any) contractsaccess.Response {
				if name == "Gate Before denial" {
					return frameworkaccess.NewDenyResponse("Additional verification is required.")
				}
				return nil
			})
			ctx := transferActor(t)
			if name == "missing actor" {
				ctx = t.Context()
			}
			if name == "tenant actor" {
				ctx = scope.WithTenant(ctx, 7)
			}
			resolutions := 0
			app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) {
				resolutions++
				return nil, errors.New("private database factory")
			})
			err := registeredTransfer(t, r)(ctx, usecases.TransferPayload{Tenant: 7, Connection: "isolated"})
			if errs.KindOf(err) != errs.Forbidden || !errors.Is(err, domain.ErrForbidden) || resolutions != 0 {
				t.Fatalf("permission rejection reached storage or lost classification: %v, resolutions=%d", err, resolutions)
			}
			wantChecks := 1
			if name == "missing actor" || name == "tenant actor" || name == "Gate Before denial" {
				wantChecks = 0
			}
			if grants.calls != wantChecks {
				t.Fatalf("grant lookups = %d, want %d", grants.calls, wantChecks)
			}
		})
	}
}

func TestTransferRejectsUnhealthyRegistryBeforeGateAndStorage(t *testing.T) {
	for _, name := range []string{"missing", "unfinished", "late contribution"} {
		t.Run(name, func(t *testing.T) {
			app, r := prepareTransferJob(t)
			handle := registeredTransfer(t, r)
			if name != "unfinished" {
				if err := r.Finalize(); err != nil {
					t.Fatal(err)
				}
			}
			if name == "missing" {
				app.Instance("core.modules", nil)
				app.Fresh("core.modules")
			}
			if name == "late contribution" {
				jobs.Jobs.Add(module.For(app, "tenancy"), transferJob(app))
			}
			resolutions := 0
			for _, key := range []string{binding.Gate, DatabasesBinding} {
				app.Bind(key, func(contractsfoundation.Application) (any, error) {
					resolutions++
					return nil, errors.New("private dependency")
				})
			}
			err := handle(transferActor(t), usecases.TransferPayload{Tenant: 7})
			if err == nil || errs.KindOf(err) != errs.Unavailable || resolutions != 0 || strings.Contains(err.Error(), "private") {
				t.Fatalf("unhealthy registry reached dependencies: %v, resolutions=%d", err, resolutions)
			}
		})
	}
}

func TestTransferKeepsCancellationAndCompleteGateFailureCauses(t *testing.T) {
	private := errors.New("private permission storage")
	typed := errs.Wrap(private, errs.Unavailable, "sample.permission_unavailable")
	wrapped := fmt.Errorf("private permission wrapper: %w", typed)
	for _, name := range []string{"cancelled before Gate", "cancelled during Gate", "failure before Gate", "failure during Gate", "lookup failure without request state"} {
		t.Run(name, func(t *testing.T) {
			app, r := transferJobApp(t)
			ctx, cancel := context.WithCancel(transferActor(t))
			defer cancel()
			var failures *coredatabase.RequestFailures
			if name != "lookup failure without request state" {
				ctx, failures = coredatabase.WithRequestFailures(ctx)
			}
			grants := &transferGrants{allow: true}
			if name == "lookup failure without request state" {
				grants.err = wrapped
			}
			allowTransfer(t, app, grants, func(gateCtx context.Context, _ string, _ map[string]any) contractsaccess.Response {
				if name == "cancelled during Gate" {
					cancel()
				}
				if name == "failure during Gate" {
					coredatabase.FailuresFrom(gateCtx).Mark(wrapped)
				}
				return nil
			})
			if name == "cancelled before Gate" {
				cancel()
			}
			if name == "failure before Gate" {
				failures.Mark(wrapped)
			}
			resolutions := 0
			app.Bind(DatabasesBinding, func(contractsfoundation.Application) (any, error) {
				resolutions++
				return nil, nil
			})
			err := registeredTransfer(t, r)(ctx, usecases.TransferPayload{Tenant: 7})
			if err == nil || resolutions != 0 || strings.Contains(err.Error(), "private") {
				t.Fatalf("failed admission reached storage or leaked: %v, %d", err, resolutions)
			}
			if strings.HasPrefix(name, "cancelled") {
				if !errors.Is(err, context.Canceled) || errs.KindOf(err) != errs.Timeout {
					t.Fatalf("lost cancellation: %v", err)
				}
			} else if !errors.Is(err, wrapped) || !errors.Is(err, typed) || !errors.Is(err, private) || errs.KindOf(err) != errs.Unavailable || errs.CodeOf(err) != typed.Code {
				t.Fatalf("lost complete permission failure cause: %v", err)
			}
		})
	}
}
