package contracts

import (
	"context"

	"github.com/gorazana/core/authz/permissionset"
	"github.com/gorazana/core/requestmemo"
)

type storeKey struct{}

// WithStore records physical storage selected by trusted tenant resolution or
// a locked storage operation. It does not grant or change the tenant identity.
func WithStore(ctx context.Context, connection string) context.Context {
	if previous, ok := Store(ctx); ok && previous == connection {
		return ctx
	}
	// A restore may select another physical store for the same tenant. Scope
	// identifies that tenant, so its memo keys cannot distinguish the stores.
	// Give the child operation fresh caches without clearing the parent's.
	ctx = permissionset.With(requestmemo.With(ctx))
	return context.WithValue(ctx, storeKey{}, connection)
}

// Store returns the physical store selected for this operation. The tenant
// identity is carried separately and exclusively by kernel/scope.
func Store(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	connection, ok := ctx.Value(storeKey{}).(string)
	return connection, ok && connection != ""
}
