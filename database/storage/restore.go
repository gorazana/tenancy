package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

// SnapshotSchemas lists the registered tables an archive must hold, in
// registry order, then names the retired tables it may hold. A retired
// table's columns are those the archive recorded when it was taken.
func (m *Manager) SnapshotSchemas(ctx context.Context) ([]corecontracts.TenantTableDefinition, error) {
	c, err := m.connection(m.shared)
	if err != nil {
		return nil, err
	}
	if err := m.verifyRegistry(ctx, c); err != nil {
		return nil, err
	}
	schemas, err := m.activeTables(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, name := range m.retired {
		schemas = append(schemas, corecontracts.TenantTableDefinition{Name: name, Retired: true})
	}
	// Purged tables may appear in an archive taken before their purge.
	for _, name := range m.purged {
		schemas = append(schemas, corecontracts.TenantTableDefinition{Name: name, Retired: true, Purged: true})
	}
	return schemas, nil
}

// restoreSchemas checks an archive's table list against this registry: every
// registered table, in order and unchanged, plus any retired tables. It
// returns the retired ones in declared order (parents first).
func (m *Manager) restoreSchemas(active, schemas []corecontracts.TenantTableDefinition) ([]corecontracts.TenantTableDefinition, error) {
	retired := map[string]corecontracts.TenantTableDefinition{}
	skipped := map[string]bool{}
	next := 0
	for _, schema := range schemas {
		if m.purgedSet[schema.Name] {
			// Its data was purged deliberately: the archive is accepted and
			// this table's rows are not restored.
			if skipped[schema.Name] {
				return nil, fmt.Errorf("restore schema repeats %s", schema.Name)
			}
			skipped[schema.Name] = true
			continue
		}
		if m.retiredSet[schema.Name] {
			if _, repeated := retired[schema.Name]; repeated {
				return nil, fmt.Errorf("restore schema repeats %s", schema.Name)
			}
			table := corecontracts.TenantTableDefinition{Name: schema.Name, Columns: slices.Clone(schema.Columns), PrimaryKey: slices.Clone(schema.PrimaryKey), Retired: true,
				Engine: schema.Engine, ColumnTypes: slices.Clone(schema.ColumnTypes)}
			if err := validRetiredDefinition(table); err != nil {
				return nil, err
			}
			retired[schema.Name] = table
			continue
		}
		if next >= len(active) {
			return nil, errors.New("restore schema table set mismatch")
		}
		table := active[next]
		if schema.Name != table.Name || !slices.Equal(schema.Columns, table.Columns) || !slices.Equal(schema.PrimaryKey, table.PrimaryKey) {
			return nil, fmt.Errorf("restore schema mismatch for %s", table.Name)
		}
		next++
	}
	if next != len(active) {
		return nil, errors.New("restore schema table set mismatch")
	}
	out := make([]corecontracts.TenantTableDefinition, 0, len(retired))
	for _, name := range m.retired {
		if table, ok := retired[name]; ok {
			out = append(out, table)
		}
	}
	return out, nil
}
func (m *Manager) restoreMarker(ctx context.Context, c connection, marker corecontracts.TenantRestoreMarker) error {
	if m.byName[marker.Table] == "" || marker.OperationID == "" || len(marker.OperationID) > 128 {
		return errors.New("restore receipt must use a registered tenant operation marker table")
	}
	table, err := m.activeTable(ctx, c, marker.Table)
	if err != nil {
		return err
	}
	if !slices.Equal(table.Columns, []string{"tenant_id", "operation_id"}) || !slices.Equal(table.PrimaryKey, []string{"tenant_id", "operation_id"}) {
		return errors.New("restore receipt must use a registered tenant operation marker table")
	}
	return nil
}
func (m *Manager) RestoreReceipt(ctx context.Context, marker corecontracts.TenantRestoreMarker) (bool, error) {
	scope := kernelscope.From(ctx)
	store, selected := contracts.Store(ctx)
	if scope.Tenant == 0 || !selected {
		return false, errors.New("restore receipt requires a trusted tenant scope")
	}
	c, err := m.connection(store)
	if err != nil {
		return false, err
	}
	if err := m.restoreMarker(ctx, c, marker); err != nil {
		return false, err
	}
	var exists bool
	err = c.pool.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(marker.Table)+" WHERE tenant_id = "+c.placeholder(1)+" AND operation_id = "+c.placeholder(2)+")", uint(scope.Tenant), marker.OperationID).Scan(&exists)
	return exists, err
}

// ImportSnapshot is physical storage infrastructure. The caller holds the
// target tenant's exclusive operation lock, after validating all archive hashes.
// All registered target rows and the receipt commit together or all roll back.
func (m *Manager) ImportSnapshot(ctx context.Context, sourceTenant uint, source corecontracts.TenantRestoreSource, marker corecontracts.TenantRestoreMarker) error {
	scope := kernelscope.From(ctx)
	store, selected := contracts.Store(ctx)
	if scope.Tenant == 0 || !selected || sourceTenant == 0 || source == nil {
		return errors.New("restore requires trusted source and target tenants")
	}
	c, err := m.connection(store)
	if err != nil {
		return err
	}
	if err = m.verifyRegistry(ctx, c); err != nil {
		return err
	}
	if err = m.restoreMarker(ctx, c, marker); err != nil {
		return err
	}
	active, err := m.activeTables(ctx, c)
	if err != nil {
		return err
	}
	archived, err := m.restoreSchemas(active, source.Tables())
	if err != nil {
		return err
	}
	// Everything the target holds for this organisation is replaced: its
	// registered tables and the retired tables present in this store.
	target, err := m.carried(ctx, c)
	if err != nil {
		return err
	}
	tx, err := c.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = exemptIdleTimeout(ctx, tx, c.config.Driver); err != nil {
		return err
	}
	if c.config.Driver == "PostgreSQL" && len(target) > 0 {
		names := make([]string, len(target))
		for i, t := range target {
			names[i] = c.table(t.Name)
		}
		if _, err = tx.ExecContext(ctx, "LOCK TABLE "+strings.Join(names, ",")+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
	} else if c.config.Driver == "SQLite" {
		if _, err = tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
			return err
		}
	}
	if err = deferConstraints(ctx, tx, c.config.Driver); err != nil {
		return err
	}
	var committed bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(marker.Table)+" WHERE tenant_id = "+c.placeholder(1)+" AND operation_id = "+c.placeholder(2)+")", uint(scope.Tenant), marker.OperationID).Scan(&committed); err != nil {
		return err
	}
	if committed {
		return nil
	}
	if err = deleteRows(ctx, tx, c, target, uint(scope.Tenant)); err != nil {
		return err
	}
	// Retired tables travel as the archive recorded them. A target that
	// lacks one receives a data-only copy, in this same transaction, when
	// the archive has rows for it.
	imports := slices.Clone(active)
	for _, table := range archived {
		held := slices.IndexFunc(target, func(t corecontracts.TenantTableDefinition) bool { return t.Name == table.Name })
		if held >= 0 {
			if !sameColumns(table, target[held]) {
				return fmt.Errorf("restore cannot carry retained table %s: its columns differ from the table in the target store", table.Name)
			}
			// Early, column-named refusal for PostgreSQL when both sides'
			// types are known and the archive has rows for a real table:
			// only the same type or a true widening is accepted. Whatever
			// this cannot see (types unknown on a side, SQLite's column
			// affinity, a data-only copy) is caught by the read-back
			// comparison in importTable.
			if recorded, ok := recordedColumns(table, c.config.Driver); ok {
				// The target's types come straight from its catalogue, so
				// one column outside the type grammar hides none of the others.
				stored, err := c.opaqueColumnsOn(ctx, tx, table.Name)
				if err != nil {
					return err
				}
				if column := restoreConflict(c.config.Driver, recorded, stored); column != "" {
					copied, err := c.isRetainedCopy(ctx, tx, table.Name)
					if err != nil {
						return err
					}
					if _, rows, err := inferOpaque(ctx, source, table, c.config.Driver); err != nil && !errors.Is(err, errOpaqueKinds) {
						return err
					} else if rows > 0 && !copied {
						return fmt.Errorf("restore cannot carry retained table %s: column %q has another type in the target store", table.Name, column)
					}
				}
			}
			imports = append(imports, table)
			continue
		}
		// The archive's own record of the column types creates the copy;
		// guessing them from this organisation's values is the fallback.
		columns, recorded := recordedColumns(table, c.config.Driver)
		inferred, rows, err := inferOpaque(ctx, source, table, c.config.Driver)
		if err != nil && (!recorded || !errors.Is(err, errOpaqueKinds)) {
			return err
		}
		if rows == 0 {
			continue
		}
		if !recorded {
			columns = inferred
		}
		if err = createOpaque(ctx, tx, c, table, columns); err != nil {
			return err
		}
		imports = append(imports, table)
	}
	for _, table := range imports {
		stream, err := source.OpenTable(ctx, table.Name)
		if err != nil {
			return err
		}
		err = importTable(ctx, tx, c, table, sourceTenant, uint(scope.Tenant), stream, source)
		closeErr := stream.Close()
		if err != nil {
			return fmt.Errorf("restore table %s: %w", table.Name, err)
		}
		if closeErr != nil {
			return closeErr
		}
		if c.config.Driver == "PostgreSQL" {
			if err = advanceSequences(ctx, tx, c, table); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO "+c.table(marker.Table)+" (tenant_id,operation_id) VALUES ("+c.placeholder(1)+","+c.placeholder(2)+")", uint(scope.Tenant), marker.OperationID); err != nil {
		return err
	}
	return tx.Commit()
}
func importTable(ctx context.Context, tx *sql.Tx, c connection, table corecontracts.TenantTableDefinition, sourceTenant, targetTenant uint, stream io.Reader, source corecontracts.TenantRestoreSource) error {
	placeholders := make([]string, len(table.Columns))
	for i := range placeholders {
		placeholders[i] = c.placeholder(i + 1)
	}
	query := "INSERT INTO " + c.table(table.Name) + " (" + columnsSQL(table.Columns) + ") "
	if c.config.Driver == "PostgreSQL" {
		query += "OVERRIDING SYSTEM VALUE "
	}
	query += "VALUES (" + strings.Join(placeholders, ",") + ")"
	statement, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer statement.Close()
	decoder := json.NewDecoder(stream)
	discriminator := slices.Index(table.Columns, "tenant_id")
	var pending [][]any
	// A retired table's columns are whatever the target store holds, and no
	// registry vouches for their types. Its restored rows are therefore
	// read back and compared with the archive (see restoredRows).
	var archived restoredRows
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var row []corecontracts.TenantSnapshotValue
		err := decoder.Decode(&row)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if len(row) != len(table.Columns) || discriminator < 0 || row[discriminator].Kind != "int" || row[discriminator].Data != strconv.FormatUint(uint64(sourceTenant), 10) {
			return errors.New("restore row has invalid columns or another tenant discriminator")
		}
		row[discriminator] = corecontracts.TenantSnapshotValue{Kind: "int", Data: strconv.FormatUint(uint64(targetTenant), 10)}
		if err = source.RewriteRow(ctx, table, row); err != nil {
			return err
		}
		if row[discriminator].Kind != "int" || row[discriminator].Data != strconv.FormatUint(uint64(targetTenant), 10) {
			return errors.New("restore rewriter changed tenant ownership")
		}
		values := make([]any, len(row))
		for i, v := range row {
			values[i], err = decodeSnapshotValue(v)
			if err != nil {
				return err
			}
		}
		if table.Retired {
			archived.add(row)
		}
		err = insertRestoreRow(ctx, tx, statement, c, values)
		if err != nil {
			if isRestoreForeignKey(err) && c.config.Driver == "PostgreSQL" {
				pending = append(pending, values)
			} else {
				return err
			}
		}
	}
	for len(pending) > 0 {
		next := make([][]any, 0, len(pending))
		var last error
		for _, values := range pending {
			if err := insertRestoreRow(ctx, tx, statement, c, values); err != nil {
				if !isRestoreForeignKey(err) {
					return err
				}
				last = err
				next = append(next, values)
			}
		}
		if len(next) == len(pending) {
			return last
		}
		pending = next
	}
	if !table.Retired {
		return nil
	}
	stored, err := readRestored(ctx, tx, c, table, targetTenant)
	if err != nil {
		return err
	}
	if stored != archived {
		return fmt.Errorf("restore verification failed for retained table %s: the target store's columns did not keep the archived values unchanged; nothing was written", table.Name)
	}
	return nil
}

// restoredRows is an order-independent digest of rows as typed snapshot
// values. A restore has no source store to compare with, so for a retired
// table it compares what the archive holds with what the target store
// returns after the insert. A column that rounded a number, dropped a
// fraction or a time zone, or changed '007' into 7 makes the two differ, and
// the restore is refused inside its transaction.
//
// Integers, decimals and text are compared by their written form, so an
// integer restored into a wider numeric column or a decimal kept as text
// still matches; times are compared as instants.
type restoredRows struct {
	count    uint64
	sum, xor uint64
}

func (d *restoredRows) add(row []corecontracts.TenantSnapshotValue) {
	hash := sha256.New()
	for _, value := range row {
		kind, data := value.Kind, value.Data
		switch kind {
		case "int", "float", "text":
			kind = "scalar"
		case "time":
			if at, err := time.Parse(time.RFC3339Nano, data); err == nil {
				data = at.UTC().Format(time.RFC3339Nano)
			}
		}
		hash.Write([]byte(kind))
		hash.Write([]byte{0})
		hash.Write([]byte(data))
		hash.Write([]byte{0})
	}
	word := binary.BigEndian.Uint64(hash.Sum(nil))
	d.count++
	d.sum += word
	d.xor ^= word
}

func readRestored(ctx context.Context, tx *sql.Tx, c connection, table corecontracts.TenantTableDefinition, tenantID uint) (restoredRows, error) {
	var digest restoredRows
	rows, err := tx.QueryContext(ctx, "SELECT "+columnsSQL(table.Columns)+" FROM "+c.table(table.Name)+" WHERE tenant_id = "+c.placeholder(1), tenantID)
	if err != nil {
		return digest, err
	}
	defer rows.Close()
	for rows.Next() {
		values, err := scanValues(rows, len(table.Columns))
		if err != nil {
			return digest, err
		}
		row := make([]corecontracts.TenantSnapshotValue, len(values))
		for i, value := range values {
			if row[i], err = snapshotValue(value); err != nil {
				return digest, fmt.Errorf("restore verification of %s.%s: %w", table.Name, table.Columns[i], err)
			}
		}
		digest.add(row)
	}
	return digest, rows.Err()
}
func insertRestoreRow(ctx context.Context, tx *sql.Tx, statement *sql.Stmt, c connection, values []any) error {
	if c.config.Driver != "PostgreSQL" {
		_, err := statement.ExecContext(ctx, values...)
		return err
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT tenant_restore_row"); err != nil {
		return err
	}
	_, err := statement.ExecContext(ctx, values...)
	if err != nil {
		if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT tenant_restore_row"); rollbackErr != nil {
			return rollbackErr
		}
	}
	if _, releaseErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT tenant_restore_row"); releaseErr != nil {
		return releaseErr
	}
	return err
}
func isRestoreForeignKey(err error) bool {
	var coded interface{ SQLState() string }
	return errors.As(err, &coded) && coded.SQLState() == "23503"
}
func decodeSnapshotValue(v corecontracts.TenantSnapshotValue) (any, error) {
	switch v.Kind {
	case "null":
		if v.Data != "" {
			return nil, errors.New("invalid SQL null in backup")
		}
		return nil, nil
	case "text":
		return v.Data, nil
	case "bytes":
		return base64.StdEncoding.DecodeString(v.Data)
	case "int":
		return strconv.ParseInt(v.Data, 10, 64)
	case "float":
		n, err := strconv.ParseFloat(v.Data, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, errors.New("invalid numeric backup value")
		}
		return n, nil
	case "bool":
		return strconv.ParseBool(v.Data)
	case "time":
		return time.Parse(time.RFC3339Nano, v.Data)
	default:
		return nil, errors.New("unsupported SQL backup value kind")
	}
}
