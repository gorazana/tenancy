package scoped

import (
	"context"

	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/tenancy/database/migrations/internal/profilekey"
)

// RenameProfileWorkspace preserves member preferences on the selected store
// (R32.2). No process-global schema or connection is consulted.
func RenameProfileWorkspace(ctx context.Context, s schema.Schema) error {
	return profilekey.Rename(ctx, s, true)
}
