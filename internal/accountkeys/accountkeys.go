package accountkeys

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/goravel/framework/contracts/database/schema"
)

// Detach removes only foreign keys containing user_id from
// a table owned by the caller. Identity providers own account existence and
// status; shared consumers must not require their physical account tables.
// Other columns, constraints, data, indexes and triggers are preserved. The
// operation is idempotent and uses the supplied connection's explicit schema.
func Detach(s schema.Schema, name string) error {
	if name == "" || strings.Contains(name, ".") {
		return errors.New("account constraint migration requires an unqualified table name")
	}
	config := s.Orm().Config()
	table := config.Prefix + name
	pool, err := s.Orm().DB()
	if err != nil {
		return err
	}
	switch config.Driver {
	case "SQLite":
		var count int
		if err := pool.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM pragma_foreign_key_list(?) WHERE "from" = 'user_id'`, table).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		return detachSQLiteAccountForeignKeys(context.Background(), pool, table)
	case "PostgreSQL":
		return detachPostgresAccountForeignKeys(context.Background(), pool, config.Schema, table)
	default:
		return fmt.Errorf("unsupported account migration database driver %q", config.Driver)
	}
}

func detachPostgresAccountForeignKeys(ctx context.Context, pool *sql.DB, namespace, table string) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT n.nspname, c.conname FROM pg_constraint c JOIN pg_class r ON r.oid=c.conrelid JOIN pg_namespace n ON n.oid=r.relnamespace WHERE c.contype='f' AND r.relname=$1 AND n.nspname=COALESCE(NULLIF($2,''),current_schema()) AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid=r.oid AND a.attnum=ANY(c.conkey) AND a.attname='user_id') ORDER BY c.conname`, table, namespace)
	if err != nil {
		return err
	}
	var clauses []string
	for rows.Next() {
		var foundSchema, name string
		if err = rows.Scan(&foundSchema, &name); err != nil {
			rows.Close()
			return err
		}
		namespace = foundSchema
		clauses = append(clauses, "DROP CONSTRAINT "+quoteIdentifier(name))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(clauses) > 0 {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE "+quoteIdentifier(namespace)+"."+quoteIdentifier(table)+" "+strings.Join(clauses, ", ")); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func quoteIdentifier(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// SQLite has no DROP CONSTRAINT. Rebuild on one dedicated connection, with
// foreign keys disabled before the transaction so incoming references cannot
// cascade while the old table is replaced. All DDL and data changes roll back
// together, and the connection's original PRAGMA settings are restored.
func detachSQLiteAccountForeignKeys(ctx context.Context, pool *sql.DB, table string) (err error) {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var enabled, legacyAlter int
	if err = conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled); err != nil {
		return err
	}
	if err = conn.QueryRowContext(ctx, "PRAGMA legacy_alter_table").Scan(&legacyAlter); err != nil {
		return err
	}
	defer func() {
		_, restoreAlter := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA legacy_alter_table = %d", legacyAlter))
		_, restoreKeys := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA foreign_keys = %d", enabled))
		err = errors.Join(err, restoreAlter, restoreKeys)
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	// Referencing views and triggers briefly name a missing table between DROP
	// and RENAME. Legacy mode keeps SQLite from validating or rewriting them
	// while the replacement takes the original name.
	if _, err = conn.ExecContext(ctx, "PRAGMA legacy_alter_table = ON"); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var original string
	if err = tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&original); err != nil {
		return err
	}
	temporary := table + "_account_port_upgrade"
	replacement, err := withoutAccountForeignKey(original, temporary)
	if err != nil {
		return err
	}
	// Preserve custom indexes and triggers as well as the original table DDL.
	rows, err := tx.QueryContext(ctx, "SELECT sql FROM sqlite_master WHERE tbl_name = ? AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY type,name", table)
	if err != nil {
		return err
	}
	var definitions []string
	for rows.Next() {
		var definition string
		if err = rows.Scan(&definition); err != nil {
			rows.Close()
			return err
		}
		definitions = append(definitions, definition)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// table_info omits generated columns, which are recalculated by the copy.
	rows, err = tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return err
	}
	var columns []string
	for rows.Next() {
		var column string
		if err = rows.Scan(&column); err != nil {
			rows.Close()
			return err
		}
		columns = append(columns, quoteIdentifier(column))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	before, err := sqliteForeignKeyViolations(ctx, tx)
	if err != nil {
		return err
	}
	columnList := strings.Join(columns, ",")
	statements := []string{
		replacement,
		"INSERT INTO " + quoteIdentifier(temporary) + " (" + columnList + ") SELECT " + columnList + " FROM " + quoteIdentifier(table),
		"DROP TABLE " + quoteIdentifier(table),
		"ALTER TABLE " + quoteIdentifier(temporary) + " RENAME TO " + quoteIdentifier(table),
	}
	for _, statement := range append(statements, definitions...) {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	after, err := sqliteForeignKeyViolations(ctx, tx)
	if err != nil {
		return err
	}
	for constraint, count := range after {
		if count > before[constraint] {
			return errors.New("account migration would introduce invalid foreign keys")
		}
	}
	return tx.Commit()
}

// Compare violations by constraint definition, not the IDs emitted by SQLite:
// removing a constraint renumbers the remaining IDs. Require no increase in
// existing violation counts for each definition. Counts avoid relying on
// implicit rowids, which may change when a table is copied. Existing orphan
// account rows in other tables must not prevent their subsequent migrations.
func sqliteForeignKeyViolations(ctx context.Context, tx *sql.Tx) (map[string]int, error) {
	type reference struct {
		table string
		id    int
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	counts := make(map[reference]int)
	for rows.Next() {
		var key reference
		var rowID sql.NullInt64
		var parent string
		if err := rows.Scan(&key.table, &rowID, &parent, &key.id); err != nil {
			rows.Close()
			return nil, err
		}
		counts[key]++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	type column struct {
		From string
		To   sql.NullString
	}
	type definition struct {
		Table, Parent, OnUpdate, OnDelete, Match string
		Columns                                  []column
	}
	definitions := make(map[reference]*definition)
	read := make(map[string]bool)
	for key := range counts {
		if read[key.table] {
			continue
		}
		read[key.table] = true
		rows, err := tx.QueryContext(ctx, `SELECT id,"table","from","to",on_update,on_delete,match FROM pragma_foreign_key_list(?) ORDER BY id,seq`, key.table)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var item definition
			var pair column
			if err := rows.Scan(&id, &item.Parent, &pair.From, &pair.To, &item.OnUpdate, &item.OnDelete, &item.Match); err != nil {
				rows.Close()
				return nil, err
			}
			item.Table = key.table
			foreignKey := reference{table: key.table, id: id}
			if definitions[foreignKey] == nil {
				definitions[foreignKey] = &item
			}
			definitions[foreignKey].Columns = append(definitions[foreignKey].Columns, pair)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	violations := make(map[string]int, len(counts))
	for key, count := range counts {
		constraint := definitions[key]
		if constraint == nil {
			return nil, fmt.Errorf("cannot identify foreign key %d on %q", key.id, key.table)
		}
		signature, err := json.Marshal(constraint)
		if err != nil {
			return nil, err
		}
		violations[string(signature)] += count
	}
	return violations, nil
}

// The historical schema builder emitted table-level constraints. Only the
// user_id constraint is removed; every column, default and other constraint is
// copied verbatim. Unrecognized layouts fail before any table is modified.
var accountForeignKey = regexp.MustCompile("(?is)^\\s*(?:CONSTRAINT\\s+(?:\"(?:[^\"]|\"\")*\"|`[^`]*`|\\[[^]]*\\]|[^\\s]+)\\s+)?FOREIGN\\s+KEY\\s*\\(([^)]*)\\)\\s+REFERENCES\\b")

func isAccountForeignKey(field string) bool {
	match := accountForeignKey.FindStringSubmatch(field)
	if len(match) != 2 {
		return false
	}
	for _, column := range strings.Split(match[1], ",") {
		if strings.EqualFold(strings.Trim(strings.TrimSpace(column), "\"`[]"), "user_id") {
			return true
		}
	}
	return false
}

func withoutAccountForeignKey(original, table string) (string, error) {
	var quote byte
	depth, start, body, end := 0, -1, -1, -1
	var fields []string
	for i := 0; i < len(original); i++ {
		char := original[i]
		if quote != 0 {
			if char == quote {
				if i+1 < len(original) && original[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch char {
		case '\'', '"', '`':
			quote = char
		case '[':
			quote = ']'
		case '(':
			depth++
			if body == -1 {
				body, start = i, i+1
			}
		case ',':
			if depth == 1 {
				fields = append(fields, original[start:i])
				start = i + 1
			}
		case ')':
			depth--
			if depth == 0 {
				fields = append(fields, original[start:i])
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if body < 0 || end < 0 || quote != 0 || depth != 0 {
		return "", errors.New("cannot safely read the account-linked table definition")
	}
	kept := make([]string, 0, len(fields))
	removed := 0
	for _, field := range fields {
		if isAccountForeignKey(field) {
			removed++
		} else {
			kept = append(kept, field)
		}
	}
	if removed == 0 {
		return "", errors.New("account foreign key is not a supported table-level constraint")
	}
	return "CREATE TABLE " + quoteIdentifier(table) + " (" + strings.Join(kept, ",") + ")" + original[end+1:], nil
}
