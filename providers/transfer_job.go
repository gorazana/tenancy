package providers

import (
	"context"
	"errors"
	"time"

	contractsaccess "github.com/goravel/framework/contracts/auth/access"
	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

func transferJob(app foundation.Application) jobs.Definition {
	return jobs.Definition{
		Name: usecases.TransferJob, Timeout: 6 * time.Hour, MaxAttempts: 3,
		Backoff: time.Minute, Unique: true,
		Handle: jobs.Handler(func(ctx context.Context, move usecases.TransferPayload) error {
			if err := requireTransferPermission(app, ctx); err != nil {
				return err
			}
			return runTransfer(app, ctx, move)
		}),
	}
}

func requireTransferPermission(app foundation.Application, ctx context.Context) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			cause, _ := failure.(error)
			err = transferUnavailable(cause)
		}
	}()
	if ctx == nil || scope.From(ctx).Actor.ID == 0 || scope.From(ctx).Tenant != 0 {
		return transferForbidden()
	}
	if err := ctx.Err(); err != nil {
		return transferRuntimeError(err)
	}
	if err := coredatabase.FailuresFrom(ctx).Err(); err != nil {
		return transferRuntimeError(err)
	}
	registry, err := module.Of(app)
	if err != nil {
		return err
	}
	if _, err := registry.Observe(); err != nil {
		return transferUnavailable(err)
	}
	if !registry.Enabled(ctx, "tenancy") {
		return transferForbidden()
	}
	gate, err := makeService[contractsaccess.Gate](app, binding.Gate)
	if err != nil {
		return transferUnavailable(err)
	}
	gateContext := ctx
	if coredatabase.FailuresFrom(gateContext) == nil {
		gateContext, _ = coredatabase.WithRequestFailures(gateContext)
	}
	allowed := gate.WithContext(gateContext).Allows("tenancy.databases.transfer", nil)
	if err := gateContext.Err(); err != nil {
		return transferRuntimeError(err)
	}
	if err := coredatabase.FailuresFrom(gateContext).Err(); err != nil {
		return transferRuntimeError(err)
	}
	if !allowed {
		return transferForbidden()
	}
	return nil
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

func transferForbidden() *errs.Error {
	return errs.Wrap(domain.ErrForbidden, errs.Forbidden, "tenancy.transfer.forbidden")
}

func transferUnavailable(cause error) *errs.Error {
	if cause != nil {
		return errs.Wrap(cause, errs.Unavailable, "tenancy.transfer.unavailable")
	}
	return errs.New(errs.Unavailable, "tenancy.transfer.unavailable", "")
}
