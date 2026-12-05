package landlord

import (
	"context"

	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/database/migrations/internal/profilekey"
)

// RenameProfileWorkspace preserves installation preferences for Tenancy's
// profile app when its key moves into the owning module's namespace (R32.2).
type RenameProfileWorkspace struct{}

func (*RenameProfileWorkspace) Signature() string {
	return "20261205000000_rename_profile_workspace"
}

func (*RenameProfileWorkspace) Up() error {
	return profilekey.Rename(context.Background(), facades.Schema(), false)
}

// A rollback cannot distinguish pre-existing new-key preferences from moved
// rows, or recover the superseded old-key duplicates. Keep the saved state.
func (*RenameProfileWorkspace) Down() error { return nil }
