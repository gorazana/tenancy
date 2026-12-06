package providers

import (
	"context"
	"errors"
	"time"

	"github.com/goravel/framework/contracts/foundation"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/usecases"
)

func transferJob(app foundation.Application, checker corecontracts.PermissionChecker) jobs.Definition {
	return jobs.Definition{
		Name: usecases.TransferJob, Timeout: 6 * time.Hour, MaxAttempts: 3,
		Backoff: time.Minute, Unique: true,
		Handle: jobs.Handler(func(ctx context.Context, move usecases.TransferPayload) error {
			if err := requireTransferPermission(checker, ctx); err != nil {
				return err
			}
			return runTransfer(app, ctx, move)
		}),
	}
}

// Jobs carry the actor restored by the runner. Do not authenticate that actor
// as an HTTP request, or ask the request Gate to manufacture an identity.
func requireTransferPermission(checker corecontracts.PermissionChecker, ctx context.Context) error {
	actor := scope.From(ctx).Actor
	if actor.Kind != scope.System {
		if actor.ID == 0 {
			return errs.New(errs.Forbidden, "tenancy.transfer.permission_revoked", "")
		}
		allowed, err := checker.Allows(ctx, uint(actor.ID), "tenancy.databases.transfer")
		if err != nil {
			return err
		}
		if !allowed {
			return errs.New(errs.Forbidden, "tenancy.transfer.permission_revoked", "")
		}
	}
	return ctx.Err()
}

func runTransfer(app foundation.Application, ctx context.Context, move usecases.TransferPayload) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			err = errs.New(errs.Internal, "tenancy.transfer.failed", "")
			if cause, ok := failure.(error); ok {
				err = errs.Wrap(cause, errs.KindOf(cause), "tenancy.transfer.failed")
			}
		}
	}()
	databases, err := makeService[*usecases.Databases](app, DatabasesBinding)
	if err != nil {
		return transferUnavailable(err)
	}
	// MoveOnce and ResumeOnce retain the owner's existing StartMove, Cutover
	// and ClearCleanup journal. A failed write is returned with its cause.
	if move.Destination != "" {
		_, err = databases.MoveOnce(ctx, move.Tenant, move.Destination, move.From)
	} else {
		err = databases.ResumeOnce(ctx, move.Tenant, move.Connection)
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, usecases.ErrUnknownDestination) {
		return errs.Wrap(err, errs.Invalid, "tenancy.transfer.invalid_destination")
	}
	return transferRuntimeError(err)
}

func transferRuntimeError(err error) *errs.Error {
	if typed, ok := err.(*errs.Error); ok && typed != nil {
		return typed
	}
	return errs.Wrap(err, errs.KindOf(err), errs.CodeOf(err))
}

func transferUnavailable(cause error) *errs.Error {
	if cause != nil {
		return errs.Wrap(cause, errs.Unavailable, "tenancy.transfer.unavailable")
	}
	return errs.New(errs.Unavailable, "tenancy.transfer.unavailable", "")
}
