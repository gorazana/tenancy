package middleware

import (
	"context"
	"errors"

	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
)

// SignedIn returns the id of the request's signed-in actor in the realm in
// scope, as core's core.identity stage resolved it (scope.Actor):
// corehttp.ErrUnauthenticated for the anonymous actor, joined with an
// Unavailable error when identity could not be resolved, so responses answer
// 503 and nobody is signed out (PERF-F2).
func SignedIn(ctx context.Context) (uint, error) {
	if ctx == nil {
		return 0, corehttp.ErrUnauthenticated
	}
	if corehttp.Unavailable(ctx) {
		return 0, errors.Join(corehttp.ErrUnauthenticated, errs.New(errs.Unavailable, "core.service.unavailable", "core.errors.unavailable"))
	}
	actor := kernelscope.From(ctx).Actor
	if actor.Kind == kernelscope.Anonymous || actor.ID == 0 {
		return 0, corehttp.ErrUnauthenticated
	}
	return uint(actor.ID), nil
}

// SignedInOperator is SignedIn for installation requests only: a tenant
// request (scope.Tenant != 0) never yields an operator.
func SignedInOperator(ctx context.Context) (uint, error) {
	if ctx != nil && kernelscope.From(ctx).Tenant != 0 {
		return 0, corehttp.ErrUnauthenticated
	}
	return SignedIn(ctx)
}
