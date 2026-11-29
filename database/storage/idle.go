package storage

import (
	"context"
	"database/sql"
)

// execer is the part of *sql.Tx exemptIdleTimeout needs.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// exemptIdleTimeout lifts PostgreSQL's idle_in_transaction_session_timeout
// (set to about 10 s on every application connection, PERF-F2) for one
// storage transaction: transfers, snapshots and restores legitimately keep a
// transaction open while the other side, the archive writer or the caller
// works. SET LOCAL ends with the transaction. Other drivers need nothing.
func exemptIdleTimeout(ctx context.Context, tx execer, driver string) error {
	if driver != "PostgreSQL" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SET LOCAL idle_in_transaction_session_timeout = 0")
	return err
}
