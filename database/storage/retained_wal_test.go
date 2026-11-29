package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/goravel/framework/contracts/database"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"

	corecontracts "github.com/gorazana/core/contracts"
)

type retainedWALState struct {
	main, wal []byte
	records   []string
	schema    []string
}

// retainedWALFixture copies a quiescent synthetic main file and its committed
// WAL into a separate store without an SHM file. No live store's coordination
// files are removed. The source connection stays open to prevent its final
// close from checkpointing away the committed WAL before the copies are made.
func retainedWALFixture(t *testing.T) (string, retainedWALState) {
	t.Helper()
	if !vfs.SupportsSharedMemory {
		t.Skip("SQLite WAL shared memory is unavailable on this platform")
	}
	directory := t.TempDir()
	source := filepath.Join(directory, "source.sqlite")
	pool, err := sql.Open("sqlite3", source)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	var mode string
	if err := pool.QueryRow(`PRAGMA journal_mode=WAL`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("enable fixture WAL: mode=%s err=%v", mode, err)
	}
	for _, statement := range []string{
		`PRAGMA wal_autocheckpoint=0`,
		`CREATE TABLE baseline (value TEXT)`,
		`PRAGMA wal_checkpoint(TRUNCATE)`,
		`CREATE TABLE archive_items (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO archive_items VALUES (1, 'retained one'), (2, 'retained two')`,
	} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	state := retainedWALState{}
	state.records, state.schema = retainedWALContents(t, pool)
	state.main, err = os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	state.wal, err = os.ReadFile(source + "-wal")
	if err != nil || len(state.wal) <= 32 {
		t.Fatalf("fixture needs committed WAL frames: bytes=%d err=%v", len(state.wal), err)
	}
	filename := filepath.Join(directory, "inspection.sqlite")
	for suffix, content := range map[string][]byte{"": state.main, "-wal": state.wal} {
		if err := os.WriteFile(filename+suffix, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Establish that table discovery must read the WAL: this separate copy of
	// the main database alone contains the baseline, but not archive_items.
	mainOnly := filepath.Join(directory, "main-only.sqlite")
	if err := os.WriteFile(mainOnly, state.main, 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := openRetainedDatabase(t.Context(), retainedProfile{config: database.Config{Driver: "SQLite", Database: mainOnly}}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	err = reader.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'archive_items'`).Scan(&count)
	reader.Close()
	if err != nil || count != 0 {
		t.Fatalf("retained table unexpectedly reached the main file: count=%d err=%v", count, err)
	}
	return filename, state
}

func retainedWALContents(t *testing.T, pool *sql.DB) (records, schema []string) {
	t.Helper()
	rows, err := pool.Query(`SELECT id, value FROM archive_items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int
		var value string
		if err := rows.Scan(&id, &value); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		records = append(records, fmt.Sprintf("%d:%s", id, value))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	rows, err = pool.Query(`SELECT type, name, COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, statement string
		if err := rows.Scan(&kind, &name, &statement); err != nil {
			t.Fatal(err)
		}
		schema = append(schema, kind+":"+name+":"+statement)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return records, schema
}

func retainedWALUnchanged(t *testing.T, filename string, before retainedWALState) {
	t.Helper()
	for suffix, original := range map[string][]byte{"": before.main, "-wal": before.wal} {
		after, err := os.ReadFile(filename + suffix)
		if err != nil || !bytes.Equal(original, after) {
			t.Fatalf("inspection changed database content in %s: %v", filepath.Base(filename+suffix), err)
		}
	}
}

func TestRetainedInspectorWALReadsCommittedTablesWithNormalCoordination(t *testing.T) {
	filename, before := retainedWALFixture(t)
	if _, err := os.Stat(filename + "-shm"); !os.IsNotExist(err) {
		t.Fatalf("fixture must begin without a coordination file: %v", err)
	}
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(t.Context(), corecontracts.RetainedTableRequest{Landlord: []string{"archive_items", "missing_table"}})
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("WAL catalog inspection failed: results=%v err=%v", results, err)
	}
	if !reflect.DeepEqual(results[0].Present, []string{"archive_items"}) || !reflect.DeepEqual(results[0].Missing, []string{"missing_table"}) {
		t.Fatalf("inspection did not see committed WAL schema: %#v", results[0])
	}
	coordination, err := os.Stat(filename + "-shm")
	if err != nil || !coordination.Mode().IsRegular() || coordination.Size() == 0 {
		t.Fatalf("pinned SQLite reader did not create normal WAL coordination: %v", err)
	}
	retainedWALUnchanged(t, filename, before)

	reader, err := openRetainedDatabase(t.Context(), retainedProfile{config: database.Config{Driver: "SQLite", Database: filename}}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	records, schema := retainedWALContents(t, reader)
	if !reflect.DeepEqual(records, before.records) || !reflect.DeepEqual(schema, before.schema) {
		t.Fatal("inspection changed committed WAL records or schema")
	}
	for _, statement := range []string{
		`INSERT INTO archive_items VALUES (3, 'must fail')`,
		`UPDATE archive_items SET value = 'must fail' WHERE id = 1`,
		`DELETE FROM archive_items WHERE id = 2`,
		`CREATE TABLE inspection_must_not_create (value TEXT)`,
		`DROP TABLE archive_items`,
	} {
		if _, err := reader.Exec(statement); !errors.Is(err, sqlite3.READONLY) {
			t.Fatalf("inspection connection did not reject a valid write as read-only: %v", err)
		}
	}
	records, schema = retainedWALContents(t, reader)
	if !reflect.DeepEqual(records, before.records) || !reflect.DeepEqual(schema, before.schema) {
		t.Fatal("rejected writes changed committed WAL records or schema")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	retainedWALUnchanged(t, filename, before)
	t.Logf("normal WAL coordination created %s (%d bytes); committed records/schema and main/WAL bytes remained unchanged", filepath.Base(filename+"-shm"), coordination.Size())
}

func TestRetainedInspectorWALInaccessibleCoordinationIsUnavailable(t *testing.T) {
	filename, before := retainedWALFixture(t)
	// An existing directory at the SHM file location is inaccessible to SQLite
	// even when tests run with elevated filesystem permissions.
	if err := os.Mkdir(filename+"-shm", 0o700); err != nil {
		t.Fatal(err)
	}
	inspector, err := NewRetainedTableInspector(retainedOptions(filename))
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspector.InspectRetainedTables(context.Background(), corecontracts.RetainedTableRequest{Landlord: []string{"archive_items"}})
	if err == nil {
		t.Fatal("inaccessible WAL coordination was accepted as a readable store")
	}
	if strings.Contains(err.Error(), filename) {
		t.Fatal("unavailable-store diagnostic exposed the configured database path")
	}
	for _, result := range results {
		if len(result.Present)+len(result.Missing) != 0 {
			t.Fatalf("unavailable WAL store was classified as present/absent tables: %#v", result)
		}
	}
	retainedWALUnchanged(t, filename, before)
	t.Log("inaccessible WAL coordination was reported as unavailable with database content unchanged")
}
