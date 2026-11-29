package storage

import (
	"context"
	"database/sql"
	"testing"
)

type recordingExecer struct{ statements []string }

func (r *recordingExecer) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	r.statements = append(r.statements, query)
	return nil, nil
}

func TestExemptIdleTimeoutOnlyOnPostgres(t *testing.T) {
	pg := &recordingExecer{}
	if err := exemptIdleTimeout(context.Background(), pg, "PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	if len(pg.statements) != 1 || pg.statements[0] != "SET LOCAL idle_in_transaction_session_timeout = 0" {
		t.Fatalf("PostgreSQL ran %q", pg.statements)
	}
	sqlite := &recordingExecer{}
	if err := exemptIdleTimeout(context.Background(), sqlite, "SQLite"); err != nil || len(sqlite.statements) != 0 {
		t.Fatalf("SQLite ran %q", sqlite.statements)
	}
}
