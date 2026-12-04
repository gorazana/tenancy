package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/goravel/framework/contracts/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"

	"github.com/gorazana/core/kernel/errs"
)

// openRetainedDatabase owns a connection that rejects data and schema writes.
// SQLite still uses normal WAL locking, which may create or update coordination
// sidecars such as -shm. Reading committed WAL state requires that coordination;
// immutable/nolock modes would weaken the diagnostic's correctness.
func openRetainedDatabase(ctx context.Context, profile retainedProfile, timeout time.Duration) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pool *sql.DB
	var err error
	switch profile.config.Driver {
	case "SQLite":
		var dsn string
		dsn, err = retainedSQLiteDSN(profile.config, timeout)
		if err == nil {
			pool, err = sqlitedriver.Open(dsn)
		}
	case "PostgreSQL":
		var config *pgx.ConnConfig
		config, err = retainedPostgresConfig(profile, timeout)
		if err == nil {
			pool = stdlib.OpenDB(*config)
		}
	default:
		err = retainedReason("database engine is unsupported")
	}
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := pool.PingContext(probe); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

var retainedSafePragma = regexp.MustCompile(`(?i)^(?:busy_timeout\s*(?:\(\s*[0-9]+\s*\)|=\s*[0-9]+)|(?:foreign_keys|query_only)\s*(?:\(\s*(?:[01]|on|off|true|false)\s*\)|=\s*(?:[01]|on|off|true|false)))$`)

func retainedSQLiteDSN(profile database.Config, timeout time.Duration) (string, error) {
	filename := profile.Dsn
	if filename == "" {
		filename = profile.Database
	}
	if strings.HasPrefix(filename, "file:") {
		u, err := url.Parse(filename)
		if err != nil || u.User != nil || (u.Host != "" && u.Host != "localhost") || u.Fragment != "" {
			return "", retainedReason("SQLite file URI is invalid")
		}
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "", retainedReason("SQLite URI parameters are invalid")
		}
		for key, values := range query {
			switch key {
			case "mode":
				if len(values) != 1 || (values[0] != "ro" && values[0] != "rw" && values[0] != "rwc") {
					return "", retainedReason("SQLite inspection requires a persistent file database")
				}
			case "_pragma":
				for _, value := range values {
					if !retainedSafePragma.MatchString(value) {
						return "", retainedReason("SQLite initialization statements are not safe for read-only inspection")
					}
				}
			case "cache", "_timefmt", "_txlock":
				// These runtime tuning options are unnecessary for metadata reads.
				// The dedicated reader always uses a private, deferred connection.
			default:
				return "", retainedReason("SQLite URI has unsupported read-only inspection parameters")
			}
		}
		filename = u.Path
		// A hierarchical drive URI spells its path /C:/..., while Windows
		// filesystem operations expect C:/....
		if strings.HasPrefix(filename, "/") && filepath.VolumeName(filename[1:]) != "" {
			filename = filename[1:]
		}
		if u.Opaque != "" {
			filename, err = url.PathUnescape(u.Opaque)
			if err != nil {
				return "", retainedReason("SQLite file URI is invalid")
			}
		}
	}
	if filename == "" || filename == ":memory:" || strings.ContainsRune(filename, 0) {
		return "", retainedReason("SQLite inspection requires a persistent file database")
	}
	filename, err := filepath.Abs(filename)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", retainedReason("SQLite database path is not a regular file")
	}
	// The stat supplies a useful missing-file error; mode=ro, not that stat,
	// prevents creation if the file disappears before SQLite opens it.
	u := sqliteFileURL(filename)
	u.RawQuery = url.Values{
		"mode": {"ro"}, "cache": {"private"}, "_txlock": {"deferred"},
		"_pragma": {"query_only(1)", "busy_timeout(" + strconv.FormatInt(max(1, timeout.Milliseconds()), 10) + ")"},
	}.Encode()
	return u.String(), nil
}

// OmitHost preserves drive-qualified paths as file:C:/... in SQLite DSNs.
func sqliteFileURL(filename string) url.URL {
	return url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(filename)}
}

func retainedPostgresConfig(profile retainedProfile, timeout time.Duration) (*pgx.ConnConfig, error) {
	p := profile.config
	dsn := p.Dsn
	if dsn == "" {
		if p.Host == "" || p.Database == "" {
			return nil, retainedReason("PostgreSQL connection profile is incomplete")
		}
		port := p.Port
		if port == 0 {
			port = 5432
		}
		sslmode := p.Sslmode
		if sslmode == "" {
			sslmode = "disable"
		}
		query := url.Values{
			"host": {p.Host}, "port": {strconv.Itoa(port)}, "dbname": {p.Database},
			"user": {p.Username}, "password": {p.Password}, "sslmode": {sslmode},
		}
		if p.Timezone != "" {
			query.Set("timezone", p.Timezone)
		}
		u := url.URL{Scheme: "postgresql", Path: "/", RawQuery: query.Encode()}
		dsn = u.String()
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if profile.databaseOverride != "" {
		config.Database = profile.databaseOverride
	}
	if config.Database == "" {
		return nil, retainedReason("PostgreSQL database name is missing")
	}
	if config.ConnectTimeout <= 0 || config.ConnectTimeout > timeout {
		config.ConnectTimeout = timeout
	}
	config.RuntimeParams["default_transaction_read_only"] = "on"
	config.RuntimeParams["statement_timeout"] = strconv.FormatInt(max(1, timeout.Milliseconds()), 10)
	config.RuntimeParams["lock_timeout"] = config.RuntimeParams["statement_timeout"]
	config.RuntimeParams["idle_in_transaction_session_timeout"] = config.RuntimeParams["statement_timeout"]
	config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	return config, nil
}

// Public diagnostics retain the error chain for cancellation/error matching but
// never print driver errors, which may contain a DSN, credential, host or path.
type retainedProblem struct {
	message string
	cause   error
}

func (e *retainedProblem) Error() string { return e.message }
func (e *retainedProblem) Unwrap() error { return e.cause }

func retainedReason(reason string) error { return &retainedProblem{message: reason} }

func retainedStoreError(name, operation string, err error) *errs.Error {
	if err == nil {
		return nil
	}
	if !connectionName.MatchString(name) {
		name = "<invalid>"
	}
	reason := "database is unavailable or its metadata cannot be read"
	var problem *retainedProblem
	var postgres *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		reason = "inspection was canceled"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "inspection timed out"
	case errors.As(err, &problem):
		reason = problem.message
	case errors.Is(err, os.ErrNotExist):
		reason = "SQLite database file is missing"
	case errors.Is(err, os.ErrPermission):
		reason = "database access was denied"
	case errors.As(err, &postgres):
		reason = "PostgreSQL metadata is unavailable (SQLSTATE " + postgres.Code + ")"
	}
	kind := errs.Unavailable
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		kind = errs.Timeout
	}
	result := errs.Wrap(err, kind, "tenancy.store.inspection_failed")
	result.Message = fmt.Sprintf("connection %q: %s: %s", name, operation, reason)
	return result
}
