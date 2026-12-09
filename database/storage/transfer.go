package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"hash"
	"slices"
	"strings"
)

func (m *Manager) Empty(ctx context.Context, name string, tenantID uint) (bool, error) {
	if tenantID == 0 {
		return false, errors.New("tenant ID is required")
	}
	c, err := m.connection(name)
	if err != nil {
		return false, err
	}
	if err := m.verifyRegistry(ctx, c); err != nil {
		return false, err
	}
	tables, err := m.carried(ctx, c)
	if err != nil {
		return false, err
	}
	for _, table := range tables {
		exists, err := c.hasRows(ctx, c.pool, table.Name, tenantID)
		if err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	return true, nil
}

// Unused reports whether a connection holds no rows for any tenant in any
// registered tenant table or retired table. Tables that were never created
// count as empty.
func (m *Manager) Unused(ctx context.Context, name string) (bool, error) {
	c, err := m.connection(name)
	if err != nil {
		return false, err
	}
	schemas := m.connectionSchema(name)
	for _, table := range m.tables {
		if !schemas.HasTable(c.config.Prefix + table) {
			continue
		}
		var exists bool
		if err := c.pool.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(table)+")").Scan(&exists); err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	// A removed module's rows are still an organisation's data.
	retired, err := m.retiredTablesOn(ctx, c.pool, c)
	if err != nil {
		return false, err
	}
	for _, table := range retired {
		var exists bool
		if err := c.pool.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(table.Name)+")").Scan(&exists); err != nil {
			return false, err
		}
		if exists {
			return false, nil
		}
	}
	return true, nil
}

// forget closes and drops a connection's cached pool; the name is never reused.
// Close is valid only for names that are never resolved again (a dropped
// tdb_* database): Goravel keeps its own per-name cache of the same pool.
// Idle connections are released by ConnMaxIdleTime (PoolLimits), never Close.
// The name leaves the lock-free snapshot before its pool is closed, so no
// new lookup is handed a closed pool. A build of name still running is
// detached and will not be published (PERF-F15d), and a cached resolver miss
// for name is dropped.
func (m *Manager) forget(name string) {
	m.connectionMu.Lock()
	defer m.connectionMu.Unlock()
	if b, ok := m.flights[name]; ok {
		b.forgotten = true
		delete(m.flights, name)
	}
	m.misses.Forget(name)
	if cached, ok := m.cachedConnection(name); ok {
		m.publishConnections(func(next map[string]connection) { delete(next, name) })
		_ = cached.pool.Close()
	}
}

// Copy prepares a verified copy in a target transaction. The caller holds the
// tenant's exclusive operation lock and journals the metadata cutover before
// Cleanup. A failed copy leaves the source untouched. resume replaces only the
// same tenant's target rows, never another tenant's rows.
func (m *Manager) Copy(ctx context.Context, tenantID uint, source, target string, resume bool) error {
	if tenantID == 0 {
		return errors.New("tenant ID is required")
	}
	src, dst, err := m.transferConnections(ctx, source, target)
	if err != nil {
		return err
	}
	// The organisation's rows live in the registered tables and in the
	// retired tables the source still holds. Both travel.
	sourceRetired, err := m.retiredTablesOn(ctx, src.pool, src)
	if err != nil {
		return err
	}
	held, err := m.carried(ctx, dst)
	if err != nil {
		return err
	}
	readOptions := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	if src.config.Driver == "SQLite" {
		// The pinned SQLite driver's ReadOnly reset is broken for ordinary
		// filename DSNs (COMMIT appends an unset query_only value). A deferred
		// transaction still gives a stable read snapshot; this path only SELECTs.
		readOptions = &sql.TxOptions{}
	}
	read, err := src.pool.BeginTx(ctx, readOptions)
	if err != nil {
		return err
	}
	defer read.Rollback()
	if err := exemptIdleTimeout(ctx, read, src.config.Driver); err != nil {
		return err
	}
	write, err := dst.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer write.Rollback()
	if err := exemptIdleTimeout(ctx, write, dst.config.Driver); err != nil {
		return err
	}
	// Retired tables may reference each other in a cycle; the foreign keys
	// are checked once, at commit, where the engine allows it.
	if err := deferConstraints(ctx, write, dst.config.Driver); err != nil {
		return err
	}
	if dst.config.Driver == "PostgreSQL" && len(held) > 0 {
		// Serialize conflicting writes and sequence repair in the target. Locks
		// are transaction-scoped and do not affect the landlord/auth database.
		tables := make([]string, len(held))
		for i, table := range held {
			tables[i] = dst.table(table.Name)
		}
		if _, err := write.ExecContext(ctx, "LOCK TABLE "+strings.Join(tables, ",")+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
	}
	for _, table := range held {
		exists, err := dst.hasRows(ctx, write, table.Name, tenantID)
		if err != nil {
			return err
		}
		if exists && !resume {
			return errors.New("tenant transfer target already contains data; resume the existing transfer explicitly")
		}
	}
	if resume {
		if err := deleteRows(ctx, write, dst, held, tenantID); err != nil {
			return err
		}
	}
	// A retired table has no migration. A target that lacks one receives a
	// data-only copy, in this same transaction, when the organisation has
	// rows to carry; a target that holds it must hold the same columns.
	copies, err := m.activeTables(ctx, src)
	if err != nil {
		return err
	}
	for _, table := range sourceRetired {
		at := slices.IndexFunc(held, func(t tenancycontracts.TenantTableDefinition) bool { return t.Name == table.Name })
		if at >= 0 {
			if !sameColumns(table, held[at]) {
				return fmt.Errorf("tenant transfer cannot carry retained table %s: its columns differ between source and target", table.Name)
			}
			// Two real tables whose column types differ in kind are a genuine
			// conflict. It matters only when this organisation has rows.
			from, _ := recordedColumns(table, src.config.Driver)
			to, _ := recordedColumns(held[at], dst.config.Driver)
			if column := conflictingType(dst.config.Driver, from, to); column != "" {
				rows, err := src.hasRows(ctx, read, table.Name, tenantID)
				if err != nil {
					return err
				}
				copiedFrom, err := src.isRetainedCopy(ctx, read, table.Name)
				if err != nil {
					return err
				}
				copiedTo, err := dst.isRetainedCopy(ctx, write, table.Name)
				if err != nil {
					return err
				}
				if rows && !copiedFrom && !copiedTo {
					return fmt.Errorf("tenant transfer cannot carry retained table %s: column %q has another type in the target store", table.Name, column)
				}
			}
			copies = append(copies, table)
			continue
		}
		exists, err := src.hasRows(ctx, read, table.Name, tenantID)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		columns, err := src.opaqueColumnsOn(ctx, read, table.Name)
		if err != nil {
			return err
		}
		if err := createOpaque(ctx, write, dst, table, columns); err != nil {
			return err
		}
		copies = append(copies, table)
	}
	for _, table := range copies {
		expected, err := copyTable(ctx, read, write, src, dst, table, tenantID)
		if err != nil {
			return fmt.Errorf("copy tenant table %s: %w", table.Name, err)
		}
		actual, err := tableDigest(ctx, write, dst, table, tenantID)
		if err != nil {
			return err
		}
		if expected != actual {
			return fmt.Errorf("tenant transfer verification failed for table %s", table.Name)
		}
		if dst.config.Driver == "PostgreSQL" {
			if err := advanceSequences(ctx, write, dst, table); err != nil {
				return err
			}
		}
	}
	if err := read.Commit(); err != nil {
		return err
	}
	if err := write.Commit(); err != nil {
		return fmt.Errorf("commit tenant copy: %w", err)
	}
	return nil
}

// Cleanup removes only the identified tenant's rows, child first, from the
// registered tables and the retired tables this store holds.
// It deliberately does not decide which connection is active; that belongs to
// the landlord's journaled transfer use case.
func (m *Manager) Cleanup(ctx context.Context, name string, tenantID uint) error {
	if tenantID == 0 {
		return errors.New("tenant ID is required")
	}
	c, err := m.connection(name)
	if err != nil {
		return err
	}
	if err := m.verifyRegistry(ctx, c); err != nil {
		return err
	}
	tables, err := m.carried(ctx, c)
	if err != nil {
		return err
	}
	tx, err := c.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := exemptIdleTimeout(ctx, tx, c.config.Driver); err != nil {
		return err
	}
	if err := deferConstraints(ctx, tx, c.config.Driver); err != nil {
		return err
	}
	if err := deleteRows(ctx, tx, c, tables, tenantID); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteRows deletes one tenant's rows from tables in reverse order: retired
// children, then retired parents, then registered tables, children first.
func deleteRows(ctx context.Context, tx *sql.Tx, c connection, tables []tenancycontracts.TenantTableDefinition, tenantID uint) error {
	for i := len(tables) - 1; i >= 0; i-- {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+c.table(tables[i].Name)+" WHERE tenant_id = "+c.placeholder(1), tenantID); err != nil {
			return err
		}
	}
	return nil
}

type digest struct {
	Count uint64
	Hash  [sha256.Size]byte
}

func copyTable(ctx context.Context, read, write *sql.Tx, src, dst connection, table tenancycontracts.TenantTableDefinition, tenantID uint) (digest, error) {
	rows, err := read.QueryContext(ctx, selectTable(src, table), tenantID)
	if err != nil {
		return digest{}, err
	}
	defer rows.Close()
	holders := make([]string, len(table.Columns))
	for i := range holders {
		holders[i] = dst.placeholder(i + 1)
	}
	query := "INSERT INTO " + dst.table(table.Name) + " (" + columnsSQL(table.Columns) + ") "
	if dst.config.Driver == "PostgreSQL" {
		query += "OVERRIDING SYSTEM VALUE "
	}
	query += "VALUES (" + strings.Join(holders, ",") + ")"
	statement, err := write.PrepareContext(ctx, query)
	if err != nil {
		return digest{}, err
	}
	defer statement.Close()
	h := sha256.New()
	result := digest{}
	for rows.Next() {
		values, err := scanValues(rows, len(table.Columns))
		if err != nil {
			return digest{}, err
		}
		if _, err := statement.ExecContext(ctx, values...); err != nil {
			return digest{}, err
		}
		if err := hashValues(h, values); err != nil {
			return digest{}, err
		}
		result.Count++
	}
	if err := rows.Err(); err != nil {
		return digest{}, err
	}
	copy(result.Hash[:], h.Sum(nil))
	return result, nil
}
func selectTable(c connection, table tenancycontracts.TenantTableDefinition) string {
	return "SELECT " + columnsSQL(table.Columns) + " FROM " + c.table(table.Name) + " WHERE tenant_id = " + c.placeholder(1) + " ORDER BY " + columnsSQL(table.PrimaryKey)
}
func tableDigest(ctx context.Context, tx *sql.Tx, c connection, table tenancycontracts.TenantTableDefinition, tenantID uint) (digest, error) {
	rows, err := tx.QueryContext(ctx, selectTable(c, table), tenantID)
	if err != nil {
		return digest{}, err
	}
	defer rows.Close()
	h := sha256.New()
	result := digest{}
	for rows.Next() {
		values, err := scanValues(rows, len(table.Columns))
		if err != nil {
			return digest{}, err
		}
		if err := hashValues(h, values); err != nil {
			return digest{}, err
		}
		result.Count++
	}
	if err := rows.Err(); err != nil {
		return digest{}, err
	}
	copy(result.Hash[:], h.Sum(nil))
	return result, nil
}
func scanValues(rows *sql.Rows, count int) ([]any, error) {
	values := make([]any, count)
	dest := make([]any, count)
	for i := range dest {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		return nil, err
	}
	return values, nil
}
func hashValues(h hash.Hash, values []any) error {
	encoded, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = h.Write(encoded)
	if err != nil {
		return err
	}
	_, err = h.Write([]byte{'\n'})
	return err
}

func advanceSequences(ctx context.Context, tx *sql.Tx, c connection, table tenancycontracts.TenantTableDefinition) error {
	for _, column := range table.Columns {
		var sequence sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT pg_get_serial_sequence($1, $2)", c.table(table.Name), column).Scan(&sequence); err != nil {
			return err
		}
		if !sequence.Valid {
			continue
		}
		// Resolve and quote the server-owned sequence identifier. Never insert
		// caller input into sequence SQL, and never reset a sequence backwards.
		var qualified string
		if err := tx.QueryRowContext(ctx, "SELECT quote_ident(n.nspname) || '.' || quote_ident(c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.oid = $1::regclass", sequence.String).Scan(&qualified); err != nil {
			return err
		}
		var increment int64
		if err := tx.QueryRowContext(ctx, "SELECT seqincrement FROM pg_sequence WHERE seqrelid = $1::regclass", sequence.String).Scan(&increment); err != nil {
			return err
		}
		// An unchanged ALTER acquires the sequence DDL lock until commit. A
		// table lock alone does not block standalone nextval while repairing.
		if _, err := tx.ExecContext(ctx, "ALTER SEQUENCE "+qualified+" INCREMENT BY "+fmt.Sprint(increment)); err != nil {
			return err
		}
		var previous int64
		var called bool
		if err := tx.QueryRowContext(ctx, "SELECT last_value, is_called FROM "+qualified).Scan(&previous, &called); err != nil {
			return err
		}
		aggregate := "MAX"
		if increment < 0 {
			aggregate = "MIN"
		}
		var boundary sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT "+aggregate+"("+quote(column)+") FROM "+c.table(table.Name)).Scan(&boundary); err != nil {
			return err
		}
		if boundary.Valid && (increment > 0 && boundary.Int64 > previous || increment < 0 && boundary.Int64 < previous || boundary.Int64 == previous && !called) {
			if _, err := tx.ExecContext(ctx, "SELECT setval($1::regclass, $2, true)", sequence.String, boundary.Int64); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateTransfer rejects unsupported engines, aliases, or incomplete table
// registrations before the landlord marks a tenant as moving. Copy repeats
// these checks defensively before mutating its target.
func (m *Manager) ValidateTransfer(ctx context.Context, source, target string) error {
	_, _, err := m.transferConnections(ctx, source, target)
	return err
}

func (m *Manager) transferConnections(ctx context.Context, source, target string) (connection, connection, error) {
	src, err := m.connection(source)
	if err != nil {
		return connection{}, connection{}, err
	}
	dst, err := m.connection(target)
	if err != nil {
		return connection{}, connection{}, err
	}
	if src.config.Driver != dst.config.Driver {
		return connection{}, connection{}, errors.New("tenant transfer requires the same SQL engine on source and target")
	}
	sourceID, err := src.identityToken(ctx)
	if err != nil {
		return connection{}, connection{}, err
	}
	targetID, err := dst.identityToken(ctx)
	if err != nil {
		return connection{}, connection{}, err
	}
	if sourceID == targetID {
		return connection{}, connection{}, errors.New("source and target resolve to the same physical tenant database")
	}
	if err := m.verifyRegistry(ctx, src); err != nil {
		return connection{}, connection{}, err
	}
	if err := m.verifyRegistry(ctx, dst); err != nil {
		return connection{}, connection{}, err
	}
	from, err := m.activeTables(ctx, src)
	if err != nil {
		return connection{}, connection{}, err
	}
	to, err := m.activeTables(ctx, dst)
	if err != nil {
		return connection{}, connection{}, err
	}
	for i, table := range from {
		if !slices.Equal(table.Columns, to[i].Columns) || !slices.Equal(table.PrimaryKey, to[i].PrimaryKey) {
			return connection{}, connection{}, fmt.Errorf("tenant table %s: columns missing or primary key differs between source and target", table.Name)
		}
	}
	return src, dst, nil
}

// deferConstraints postpones foreign-key checks to commit. SQLite defers
// every foreign key. PostgreSQL defers only constraints declared DEFERRABLE:
// a cycle of ordinary constraints whose rows reference each other still
// fails there, exactly as it did while the module was installed.
func deferConstraints(ctx context.Context, tx *sql.Tx, driver string) error {
	statement := "PRAGMA defer_foreign_keys = ON"
	if driver == "PostgreSQL" {
		statement = "SET CONSTRAINTS ALL DEFERRED"
	}
	_, err := tx.ExecContext(ctx, statement)
	return err
}
