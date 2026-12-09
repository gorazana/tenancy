package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
)

// module:purge removes a removed module's tenant tables. Only retired
// tables may be named (ADR-23 R61.7.2): a registered table belongs to an
// installed module, which is removed before it is purged. A landlord table
// that shares the database with the shared store can therefore never be
// reached here. Core's ForgetScoped refusing a registered signature is the
// second guard.
func (m *Manager) purgeTables(names []string) error {
	seen := map[string]bool{}
	for _, name := range names {
		if !identifier.MatchString(name) || reserved[name] || m.landlord[name] || seen[name] {
			return fmt.Errorf("table %q cannot be purged as tenant data", name)
		}
		if _, registered := m.byName[name]; registered {
			return fmt.Errorf("table %q belongs to an installed module and cannot be purged", name)
		}
		if !m.retiredSet[name] {
			return fmt.Errorf("table %q is not a retired tenant table", name)
		}
		seen[name] = true
	}
	return nil
}

// presentOn lists the named tables this store holds, in the given order.
// Each must carry tenant_id: anything else is not tenant data.
func (c connection) presentOn(ctx context.Context, q querier, names []string) ([]string, error) {
	var present []string
	for _, name := range names {
		held, err := c.hasTableOn(ctx, q, name)
		if err != nil {
			return nil, err
		}
		if !held {
			continue
		}
		columns, err := c.columnNamesOn(ctx, q, c.config.Prefix+name)
		if err != nil {
			return nil, err
		}
		tenantOwned := false
		for _, column := range columns {
			tenantOwned = tenantOwned || column == "tenant_id"
		}
		if !tenantOwned {
			return nil, fmt.Errorf("table %s has no tenant_id column and cannot be purged as tenant data", name)
		}
		present = append(present, name)
	}
	return present, nil
}

// ModuleRows counts rows per named table this store holds: one tenant's rows,
// or every tenant's when tenantID is zero. Tables the store lacks are absent
// from the result. It changes nothing.
func (m *Manager) ModuleRows(ctx context.Context, name string, tenantID uint, tables []string) (map[string]int64, error) {
	if err := m.purgeTables(tables); err != nil {
		return nil, err
	}
	c, err := m.connection(name)
	if err != nil {
		return nil, err
	}
	present, err := c.presentOn(ctx, c.pool, tables)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	for _, table := range present {
		query, args := "SELECT COUNT(*) FROM "+c.table(table), []any{}
		if tenantID != 0 {
			query, args = query+" WHERE tenant_id = "+c.placeholder(1), []any{tenantID}
		}
		var count int64
		if err := c.pool.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
			return nil, err
		}
		counts[table] = count
	}
	return counts, nil
}

// PurgeModuleRows deletes one tenant's rows from the named tables this store
// holds, children first (tables lists parents first), in one transaction, and
// returns the rows deleted per table. Other tenants' rows are never touched.
// The caller holds the tenant's exclusive operation lock.
func (m *Manager) PurgeModuleRows(ctx context.Context, name string, tenantID uint, tables []string) (map[string]int64, error) {
	if tenantID == 0 {
		return nil, errors.New("tenant ID is required")
	}
	if err := m.purgeTables(tables); err != nil {
		return nil, err
	}
	c, err := m.connection(name)
	if err != nil {
		return nil, err
	}
	// A retained copy set aside by a stopped adoption is a retired table again.
	if err := m.restoreAsides(ctx, c); err != nil {
		return nil, err
	}
	tx, err := c.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := exemptIdleTimeout(ctx, tx, c.config.Driver); err != nil {
		return nil, err
	}
	present, err := c.presentOn(ctx, tx, tables)
	if err != nil {
		return nil, err
	}
	deleted := map[string]int64{}
	for i := len(present) - 1; i >= 0; i-- {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+c.table(present[i])+" WHERE tenant_id = "+c.placeholder(1), tenantID)
		if err != nil {
			return nil, fmt.Errorf("purge %s: %w", present[i], err)
		}
		if deleted[present[i]], err = result.RowsAffected(); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return deleted, nil
}

// DropModuleTables drops the named tables from one store once none of them
// holds a row of any tenant, children first, together with their data-only
// copy records. If any table still holds rows nothing is dropped and the
// remaining row counts are returned: a shared table goes only after its last
// organisation.
//
// One sequence on every driver, under the store's migration lock (ADR-23
// R61.7.1): (1) check the tables are empty in a serializable transaction and
// roll it back, returning the counts if any row remains; (2) with no
// tenancy transaction open, forget the module's migration signatures through
// core's database.ForgetScoped (tenancy never writes core_scoped_migrations);
// (3) check again in a new transaction (tables locked on PostgreSQL) and
// drop. Rows that appeared between (1) and (3) keep the tables, whose
// signatures stay forgotten, and their counts are returned without an error;
// a later purge drops them once the rows are gone. Every interruption ends
// with tables present or dropped and their signatures forgotten, never a
// recorded signature without its table (R61.3). Only tables of removed
// modules are accepted (R61.7.2), so no MigrateScoped records the forgotten
// signatures again meanwhile.
func (m *Manager) DropModuleTables(ctx context.Context, name string, tables, migrations []string) (dropped []string, remaining map[string]int64, err error) {
	if err := m.purgeTables(tables); err != nil {
		return nil, nil, err
	}
	c, err := m.connection(name)
	if err != nil {
		return nil, nil, err
	}
	if err := m.restoreAsides(ctx, c); err != nil {
		return nil, nil, err
	}
	identity, err := c.identityToken(ctx)
	if err != nil {
		return nil, nil, err
	}
	ctx, release, err := m.locks.Acquire(ctx, "migration:"+identity, true)
	if err != nil {
		return nil, nil, err
	}
	defer release()

	// 1. Check, then roll back.
	tx, _, remaining, err := c.emptyModuleTables(ctx, tables)
	if err != nil || len(remaining) > 0 {
		return nil, remaining, err
	}
	if err := tx.Rollback(); err != nil {
		return nil, nil, err
	}

	// 2. Forget, with no tenancy transaction open.
	if len(migrations) > 0 {
		if m.forgetScoped == nil {
			return nil, nil, errors.New("tenant storage has no scoped-migration forgetter")
		}
		if err := m.forgetScoped(ctx, coretenancy.Store{Connection: name, Prefix: c.config.Prefix}, migrations...); err != nil {
			return nil, nil, err
		}
	}

	// 3. Check again and drop.
	tx, present, remaining, err := c.emptyModuleTables(ctx, tables)
	if err != nil || len(remaining) > 0 {
		return nil, remaining, err
	}
	defer func() { _ = tx.Rollback() }()
	for i := len(present) - 1; i >= 0; i-- {
		if _, err := tx.ExecContext(ctx, "DROP TABLE "+c.table(present[i])); err != nil {
			return nil, nil, fmt.Errorf("drop %s: %w", present[i], err)
		}
		dropped = append(dropped, present[i])
	}
	if held, err := c.hasTableOn(ctx, tx, retainedCopies); err != nil {
		return nil, nil, err
	} else if held {
		for _, table := range tables {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+c.table(retainedCopies)+" WHERE name = "+c.placeholder(1), table); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return dropped, map[string]int64{}, nil
}

// emptyModuleTables opens the purge's serializable transaction, finds which
// of tables the store holds (locked against writers on PostgreSQL) and counts
// their rows. With rows remaining, or on an error, the transaction is already
// rolled back; otherwise the caller owns it.
func (c connection) emptyModuleTables(ctx context.Context, tables []string) (*sql.Tx, []string, map[string]int64, error) {
	tx, err := c.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, nil, nil, err
	}
	fail := func(err error) (*sql.Tx, []string, map[string]int64, error) {
		_ = tx.Rollback()
		return nil, nil, nil, err
	}
	if err := exemptIdleTimeout(ctx, tx, c.config.Driver); err != nil {
		return fail(err)
	}
	present, err := c.presentOn(ctx, tx, tables)
	if err != nil {
		return fail(err)
	}
	if c.config.Driver == "PostgreSQL" && len(present) > 0 {
		// No writer may add a row between the emptiness check and the drop.
		locked := make([]string, len(present))
		for i, table := range present {
			locked[i] = c.table(table)
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE "+strings.Join(locked, ",")+" IN ACCESS EXCLUSIVE MODE"); err != nil {
			return fail(err)
		}
	}
	remaining := map[string]int64{}
	for _, table := range present {
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+c.table(table)).Scan(&count); err != nil {
			return fail(err)
		}
		if count > 0 {
			remaining[table] = count
		}
	}
	if len(remaining) > 0 {
		_ = tx.Rollback()
		return nil, nil, remaining, nil
	}
	return tx, present, remaining, nil
}
