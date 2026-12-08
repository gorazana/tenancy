package storage

import (
	"context"
	"fmt"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"strings"
)

// activeTable obtains the selected store's own metadata, never declarations
// or a cached definition from a different physical store.
func (m *Manager) activeTable(ctx context.Context, c connection, name string) (tenancycontracts.TenantTableDefinition, error) {
	table := tenancycontracts.TenantTableDefinition{Name: name}
	if err := ctx.Err(); err != nil {
		return table, err
	}
	s := m.connectionSchema(c.config.Connection)
	columns, err := s.GetColumns(name)
	if err != nil {
		// Goravel SQLite 1.18 scans PRAGMA table_xinfo's ordinal "pk"
		// into a bool; position 2 or later cannot scan. Supplement only
		// that pinned driver defect with the same live catalogue query.
		if c.config.Driver != "SQLite" || !strings.Contains(err.Error(), "name \"primary\": sql/driver: couldn't convert") || !strings.Contains(err.Error(), "into type bool") {
			return table, err
		}
		names, readErr := sqliteLiveColumnNames(ctx, c, name)
		if readErr != nil {
			return table, readErr
		}
		table.Columns = names
	} else {
		for _, col := range columns {
			table.Columns = append(table.Columns, col.Name)
		}
	}
	indexes, err := s.GetIndexes(name)
	if err != nil {
		return table, err
	}
	for _, index := range indexes {
		if index.Primary {
			if len(table.PrimaryKey) != 0 {
				return table, fmt.Errorf("tenant table %s has multiple primary keys", name)
			}
			table.PrimaryKey = append(table.PrimaryKey, index.Columns...)
		}
	}
	// The pinned SQLite 1.18 processor discards all primary-index results
	// if both its synthetic entry and the engine autoindex identify the
	// same key. Recover key order from the selected store's PK ordinals,
	// never from a declaration or inferred unique index.
	if len(table.PrimaryKey) == 0 && c.config.Driver == "SQLite" {
		table.PrimaryKey, err = c.primaryKeys(ctx, c.config.Prefix+name)
		if err != nil {
			return table, err
		}
	}
	if err := validRetiredDefinition(table); err != nil {
		return table, fmt.Errorf("invalid live tenant schema: %w", err)
	}
	return table, nil
}

func (m *Manager) activeTables(ctx context.Context, c connection) ([]tenancycontracts.TenantTableDefinition, error) {
	tables := make([]tenancycontracts.TenantTableDefinition, 0, len(m.tables))
	for _, name := range m.tables {
		table, err := m.activeTable(ctx, c, name)
		if err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, nil
}

func sqliteLiveColumnNames(ctx context.Context, c connection, name string) ([]string, error) {
	rows, err := c.pool.QueryContext(ctx, "SELECT name FROM pragma_table_xinfo(?) ORDER BY cid", c.config.Prefix+name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			return nil, err
		}
		names = append(names, column)
	}
	return names, rows.Err()
}
