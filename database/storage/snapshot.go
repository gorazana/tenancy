package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

// Snapshot must be called while the tenant's exclusive operation lock is held.
// Its transaction and reader cannot escape the callback.
func (m *Manager) Snapshot(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
	scope := kernelscope.From(ctx)
	store, selected := contracts.Store(ctx)
	if scope.Tenant == 0 || !selected || consume == nil {
		return errors.New("snapshot requires a trusted tenant scope and consumer")
	}
	c, err := m.connection(store)
	if err != nil {
		return err
	}
	if err = m.verifyRegistry(ctx, c); err != nil {
		return err
	}
	// Registered tables, then the retired tables this store still holds: a
	// backup must not silently leave a removed module's rows behind.
	tables, err := m.carried(ctx, c)
	if err != nil {
		return err
	}
	byName := make(map[string]corecontracts.TenantTableDefinition, len(tables))
	for _, table := range tables {
		byName[table.Name] = table
	}
	options := &sql.TxOptions{}
	if c.config.Driver == "PostgreSQL" {
		options.Isolation = sql.LevelRepeatableRead
		options.ReadOnly = true
	}
	tx, err := c.pool.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = exemptIdleTimeout(ctx, tx, c.config.Driver); err != nil {
		return err
	}
	reader := &snapshotReader{tx: tx, connection: c, tenantID: uint(scope.Tenant), tables: tables, byName: byName}
	if err = consume(reader); err != nil {
		return err
	}
	return tx.Commit()
}

type snapshotReader struct {
	tx         *sql.Tx
	connection connection
	tenantID   uint
	tables     []corecontracts.TenantTableDefinition
	byName     map[string]corecontracts.TenantTableDefinition
}

func (r *snapshotReader) Tables() []corecontracts.TenantTableDefinition {
	out := slices.Clone(r.tables)
	for i := range out {
		out[i].Columns = slices.Clone(out[i].Columns)
		out[i].PrimaryKey = slices.Clone(out[i].PrimaryKey)
		out[i].ColumnTypes = slices.Clone(out[i].ColumnTypes)
	}
	return out
}

func (r *snapshotReader) WriteTable(ctx context.Context, name string, out io.Writer) (int64, error) {
	table, ok := r.byName[name]
	if !ok {
		return 0, errors.New("snapshot table is not registered")
	}
	rows, err := r.tx.QueryContext(ctx, selectTable(r.connection, table), r.tenantID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	encoder := json.NewEncoder(out)
	var count int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		values, err := scanValues(rows, len(table.Columns))
		if err != nil {
			return count, err
		}
		encoded := make([]corecontracts.TenantSnapshotValue, len(values))
		for i, value := range values {
			encoded[i], err = snapshotValue(value)
			if err != nil {
				return count, fmt.Errorf("snapshot %s.%s: %w", name, table.Columns[i], err)
			}
		}
		if err := encoder.Encode(encoded); err != nil {
			return count, err
		}
		count++
	}
	return count, rows.Err()
}

func snapshotValue(value any) (corecontracts.TenantSnapshotValue, error) {
	out := corecontracts.TenantSnapshotValue{}
	switch v := value.(type) {
	case nil:
		out.Kind = "null"
	case string:
		out.Kind, out.Data = "text", v
	case []byte:
		out.Kind, out.Data = "bytes", base64.StdEncoding.EncodeToString(v)
	case int64:
		out.Kind, out.Data = "int", strconv.FormatInt(v, 10)
	case float64:
		out.Kind, out.Data = "float", strconv.FormatFloat(v, 'g', -1, 64)
	case bool:
		out.Kind, out.Data = "bool", strconv.FormatBool(v)
	case time.Time:
		out.Kind, out.Data = "time", v.Format(time.RFC3339Nano)
	default:
		return out, fmt.Errorf("unsupported SQL snapshot value %T", value)
	}
	return out, nil
}
