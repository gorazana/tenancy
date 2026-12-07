package domain

import (
	"context"

	kernelscope "github.com/gorazana/core/kernel/scope"
)

type commandKey struct{}

// WithCommand marks ctx as a tenancy Artisan command's. Commands run as
// System (ADR-23 R59.7.4); until core puts the System actor in a command's
// scope (ADR-24), this marker is how tenancy's own commands say so. It never
// puts an actor in scope and only tenancy's console package sets it.
func WithCommand(ctx context.Context) context.Context {
	return context.WithValue(ctx, commandKey{}, true)
}

// SystemWork reports whether ctx runs as System: the System actor in scope,
// or a tenancy command (WithCommand). Only System work may create a tenant
// without an operator (ADR-23 R59.8.2).
func SystemWork(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	return kernelscope.From(ctx).Actor.Kind == kernelscope.System || ctx.Value(commandKey{}) == true
}
