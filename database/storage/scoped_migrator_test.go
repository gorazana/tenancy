package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
)

// Storage tests run core's scoped-migration contract (database.MigrateScoped,
// ADR-23 R48) on their own connection doubles: registered migrations in
// order, each signature recorded in the store's core_scoped_migrations right
// after its Up, recorded signatures skipped.
func init() {
	testScopedMigrator = func(m *Manager) ScopedMigrator {
		return func(ctx context.Context, store coretenancy.Store) error {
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
				if err == nil {
					continue
				}
				if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err := migration.Up(ctx, m.connectionSchema(store.Connection)); err != nil {
					return fmt.Errorf("scoped migration %s: %w", migration.Signature, err)
				}
				if _, err := c.pool.ExecContext(ctx, "INSERT INTO "+c.table(scopedMigrations)+" (signature) VALUES ("+c.placeholder(1)+")", migration.Signature); err != nil {
					return err
				}
			}
			return nil
		}
	}
}
