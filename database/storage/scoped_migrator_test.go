package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/kernel/errs"
)

// forgetCall records one call of the ForgetScoped double.
type forgetCall struct {
	store      coretenancy.Store
	signatures []string
}

// forgetCalls lists the double's calls; forgetHook, when set, runs inside
// it before anything is deleted (its error is returned). Tests reset both.
var (
	forgetCalls []forgetCall
	forgetHook  func(c connection) error
)

// migrateCall records one call of the MigrateScoped double; migrateCalls
// lists them (tests reset it).
type migrateCall struct {
	store   coretenancy.Store
	reapply []string
}

var migrateCalls []migrateCall

// Storage tests run core's scoped-migration contract (database.MigrateScoped,
// ADR-23 R48) on their own connection doubles: registered migrations in
// order, each signature recorded in the store's core_scoped_migrations right
// after its Up, recorded signatures skipped.
func init() {
	// Core's ForgetScoped contract (ADR-23 R61.3): the store checked, a
	// registered signature refused with nothing deleted, recorded signatures
	// deleted, unknown ones ignored, a missing table not an error.
	testScopedForgetter = func(m *Manager) ScopedForgetter {
		return func(ctx context.Context, store coretenancy.Store, signatures ...string) error {
			forgetCalls = append(forgetCalls, forgetCall{store: store, signatures: signatures})
			c, err := m.connection(store.Connection)
			if err != nil {
				return err
			}
			if store.Prefix != c.config.Prefix {
				return errors.New("store prefix differs from its connection's")
			}
			for _, migration := range m.migrations {
				if slices.Contains(signatures, migration.Signature) {
					return errs.New(errs.Invalid, "core.database.scoped_migration_registered", "core.errors.invalid")
				}
			}
			if forgetHook != nil {
				if err := forgetHook(c); err != nil {
					return err
				}
			}
			held, err := c.hasTableOn(ctx, c.pool, scopedMigrations)
			if err != nil || !held {
				return err
			}
			for _, signature := range signatures {
				if _, err := c.pool.ExecContext(ctx, "DELETE FROM "+c.table(scopedMigrations)+" WHERE signature = "+c.placeholder(1), signature); err != nil {
					return err
				}
			}
			return nil
		}
	}
	testScopedMigrator = func(m *Manager) ScopedMigrator {
		return func(ctx context.Context, store coretenancy.Store, reapply ...string) error {
			migrateCalls = append(migrateCalls, migrateCall{store: store, reapply: slices.Clone(reapply)})
			for _, signature := range reapply {
				if !slices.ContainsFunc(m.migrations, func(migration ownedMigration) bool { return migration.Signature == signature }) {
					return errs.New(errs.Invalid, "core.database.scoped_migration_unknown", "core.errors.invalid")
				}
			}
			c, err := m.connection(store.Connection)
			if err != nil {
				return err
			}
			if store.Prefix != c.config.Prefix {
				return errors.New("store prefix differs from its connection's")
			}
			if _, err := c.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+c.table(scopedMigrations)+" (signature VARCHAR(255) PRIMARY KEY, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)"); err != nil {
				return err
			}
			for _, migration := range m.migrations {
				var signature string
				err := c.pool.QueryRowContext(ctx, "SELECT signature FROM "+c.table(scopedMigrations)+" WHERE signature = "+c.placeholder(1), migration.Signature).Scan(&signature)
				recorded := err == nil
				if recorded && !slices.Contains(reapply, migration.Signature) {
					continue
				}
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err := migration.Up(ctx, m.connectionSchema(store.Connection)); err != nil {
					return fmt.Errorf("scoped migration %s: %w", migration.Signature, err)
				}
				if recorded {
					continue
				}
				if _, err := c.pool.ExecContext(ctx, "INSERT INTO "+c.table(scopedMigrations)+" (signature) VALUES ("+c.placeholder(1)+")", migration.Signature); err != nil {
					return err
				}
			}
			return nil
		}
	}
}
