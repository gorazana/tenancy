// snapshots.go: tenant table definitions, snapshots and restores.
//
// These ports moved from core's root contracts package with step 15
// (ADR-23 R45, R49). Binding names are unchanged; a consumer that needs one
// declares its own interface (consumer owns the interface).
package contracts

import (
	"context"
	"errors"
	"io"
)

// TenantTableDefinition enumerates every stored column and the exact primary
// key. Register parent tables before children; all tables include tenant_id.
//
// Retired marks a table a removed module left behind (core/module
// RetiredTables). Modules never set it. No migration creates such a table, so
// a store or an archive holds it or not; Tenancy carries its rows as stored.
// A snapshot reader reports the columns and key it observed in its store.
// TenantRestores.Schemas reports only the name: the columns of a retired
// table come from the archive that carries it.
type TenantTableDefinition struct {
	Name       string
	Columns    []string
	PrimaryKey []string
	Retired    bool
	// Engine and ColumnTypes describe a retired table's stored columns as
	// the snapshot's store holds them ("SQLite" or "PostgreSQL", and each
	// column's type as that engine's catalogue prints it). A restore into
	// the same engine creates a missing table from them instead of guessing
	// types from one organisation's values.
	Engine      string
	ColumnTypes []TenantColumnType
	// Purged marks a retired table whose data module:purge removed. Only
	// TenantRestores.Schemas reports it: an archive may still list such a
	// table, and restore skips it instead of refusing the archive.
	Purged bool
}

// TenantColumnType is one stored column of a retired table.
type TenantColumnType struct {
	Name    string
	Type    string
	NotNull bool
}

// TenantSnapshotsBinding resolves the operator-only snapshot capability.
const TenantSnapshotsBinding = "tenancy.snapshots"

// TenantSnapshots fences all cooperating tenant writers with the same exclusive
// operation lock as transfers, then opens a database snapshot. The callback's
// trusted scope and reader are valid only until Capture returns. Callers must
// authorize the landlord operator before invoking this capability.
type TenantSnapshots interface {
	Capture(ctx context.Context, tenantID uint, consume func(context.Context, TenantSnapshotReader) error) error
}

// TenantSnapshotReader streams registered tables from a single read transaction.
// Tables returns copies of the registered definitions, followed by the retired
// tables this store holds; table names cannot come from archive input or
// request input. WriteTable emits typed JSON lines.
type TenantSnapshotReader interface {
	Tables() []TenantTableDefinition
	WriteTable(ctx context.Context, table string, destination io.Writer) (int64, error)
}

// TenantSnapshotValue preserves SQL nulls, bytes, exact integers and timestamps
// without JSON float conversion. Kind is null, text, bytes, int, float, bool or time.
type TenantSnapshotValue struct {
	Kind string `json:"kind"`
	Data string `json:"data,omitempty"`
}

const TenantRestoresBinding = "tenancy.restores"

// TenantRestoreRequest is trusted operator input, never tenant-host input.
// A zero TenantID creates a suspended tenant with an operation-derived identity.
// Existing targets require both suspension and ConfirmReplace, even if empty.
type TenantRestoreRequest struct {
	OperationID    string
	ActorID        uint
	TenantID       uint
	ConfirmReplace bool
	Recovery       bool
}

type TenantRestoreMarker struct{ Table, OperationID string }

// TenantRestoreSource supplies already-authenticated, schema-validated streams.
// Tables lists every registered table in registry order; it may also list
// retired tables (Schemas names them), which Tenancy restores as stored.
// RewriteRow belongs to file storage: it rewrites only its own metadata keys.
type TenantRestoreSource interface {
	Tables() []TenantTableDefinition
	OpenTable(context.Context, string) (io.ReadCloser, error)
	RewriteRow(context.Context, TenantTableDefinition, []TenantSnapshotValue) error
}

// TenantRestoreSession is valid only within WithTarget/Disposable. Tenancy keeps
// the exclusive operation lock until the callback's last publication/cleanup.
// Import commits all target rows and the supplied registered receipt together.
type TenantRestoreSession interface {
	TenantID() uint
	IsSuspended() bool
	Import(context.Context, uint, TenantRestoreSource, TenantRestoreMarker) error
	HasReceipt(context.Context, TenantRestoreMarker) (bool, error)
	Snapshot(context.Context, func(TenantSnapshotReader) error) error
	Activate(context.Context) error
	Remove(context.Context) error
}

// TenantRestores keeps physical SQL and metadata ownership in Tenancy. Backup
// validates the complete archive before calling WithTarget. Disposable restores
// into a separate physical store and always removes it; RecoverDisposable cleans
// a store left by a killed verifier. No process-wide connection is changed.
type TenantRestores interface {
	// ClaimedOperations includes completed journals whose durable fence still needs recovery.
	ClaimedOperations(context.Context) ([]string, error)
	WithOperation(context.Context, string, bool, func(context.Context) error) error
	Schemas(context.Context) ([]TenantTableDefinition, error)
	WithTarget(context.Context, TenantRestoreRequest, func(context.Context, TenantRestoreSession) error) error
	Disposable(context.Context, uint, string, func(context.Context, TenantRestoreSession) error) error
	RecoverDisposable(context.Context, uint, string, func(context.Context) error) error
}

var ErrRestoreTargetMissing = errors.New("restore target does not exist")

var ErrRestoreBusy = errors.New("restore operation is already running")
