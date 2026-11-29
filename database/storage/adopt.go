package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	corecontracts "github.com/gorazana/core/contracts"
)

// Adopting data-only copies (owner decision P3, catalogue Phase 4).
//
// A store that received a removed module's rows through a transfer or a
// restore holds them in a data-only copy (retired.go): the columns and
// primary key, without defaults, indexes or foreign keys. When the module is
// added again its tables are registered once more, and its idempotent
// migration would accept the copy as the table. Migrate rebuilds it instead:
//
//  1. the copy is renamed aside (<table>__retained) and its record removed;
//  2. the module's migrations run again for the adopted tables, creating the
//     real tables, even when the store already records their signatures;
//  3. the retained rows move in, parents first, in one transaction, and the
//     aside copies are dropped.
//
// Rows that do not fit (a column the real table lacks, a value its types or
// constraints refuse) stop step 3: the transaction rolls back, the rows stay
// in the aside copy and Migrate reports it. Every step can be run again; an
// aside copy found later resumes the adoption at step 2.
const retainedAside = "__retained"

// asideName is the name a copy is moved to while its real table is built.
func asideName(table string) (string, error) {
	name := table + retainedAside
	if len(name) > 63 {
		return "", fmt.Errorf("retained copy of %s cannot be set aside: the name %s is longer than 63 characters", table, name)
	}
	return name, nil
}

// prepareAdoption sets aside the data-only copies of registered tables and
// returns the registered tables being adopted, parents first. An aside copy
// left by an interrupted run is adopted again.
func (m *Manager) prepareAdoption(ctx context.Context, c connection) ([]corecontracts.TenantTableDefinition, error) {
	copies, err := c.retainedCopiesOn(ctx, c.pool)
	if err != nil {
		return nil, err
	}
	var adopting []corecontracts.TenantTableDefinition
	for _, table := range m.tables {
		aside, err := asideName(table.Name)
		if err != nil {
			if slices.Contains(copies, table.Name) {
				return nil, err
			}
			continue
		}
		resumed, err := c.hasTableOn(ctx, c.pool, aside)
		if err != nil {
			return nil, err
		}
		if resumed {
			adopting = append(adopting, table)
			continue
		}
		if !slices.Contains(copies, table.Name) {
			continue
		}
		present, err := c.hasTableOn(ctx, c.pool, table.Name)
		if err != nil {
			return nil, err
		}
		if !present {
			// The record outlived its table; nothing to adopt.
			if _, err := c.pool.ExecContext(ctx, "DELETE FROM "+c.table(retainedCopies)+" WHERE name = "+c.placeholder(1), table.Name); err != nil {
				return nil, err
			}
			continue
		}
		if err := c.setAside(ctx, table.Name, aside); err != nil {
			return nil, fmt.Errorf("set aside the retained copy of %s: %w", table.Name, err)
		}
		adopting = append(adopting, table)
	}
	return adopting, nil
}

// setAside renames a copy and forgets its record in one transaction. On
// PostgreSQL the primary key constraint is renamed too, so the real table
// can take the conventional name.
func (c connection) setAside(ctx context.Context, table, aside string) error {
	tx, err := c.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if c.config.Driver == "PostgreSQL" {
		var constraint string
		err := tx.QueryRowContext(ctx, "SELECT conname FROM pg_catalog.pg_constraint WHERE conrelid = $1::regclass AND contype = 'p'", c.table(table)).Scan(&constraint)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table(table)+" RENAME CONSTRAINT "+quote(constraint)+" TO "+quote(c.config.Prefix+aside+"_pkey")); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table(table)+" RENAME TO "+quote(c.config.Prefix+aside)); err != nil {
		return err
	}
	// The copy record stays until the rows have moved (finishAdoption): an
	// aside copy is still a data-only copy of <table>.
	return tx.Commit()
}

// adopts reports whether a migration creates one of the adopted tables.
func adopts(migration corecontracts.TenantMigration, adopting []corecontracts.TenantTableDefinition) bool {
	for _, table := range migration.Tables {
		if slices.ContainsFunc(adopting, func(adopted corecontracts.TenantTableDefinition) bool { return adopted.Name == table.Name }) {
			return true
		}
	}
	return false
}

// finishAdoption moves the retained rows into the real tables and drops the
// aside copies, all in one transaction.
func (m *Manager) finishAdoption(ctx context.Context, c connection, adopting []corecontracts.TenantTableDefinition) error {
	if len(adopting) == 0 {
		return nil
	}
	type move struct {
		table, aside string
		key          []string
	}
	var moves []move
	columns := map[string][]string{}
	for _, table := range adopting {
		aside, err := asideName(table.Name)
		if err != nil {
			return err
		}
		present, err := c.hasTableOn(ctx, c.pool, table.Name)
		if err != nil {
			return err
		}
		if !present {
			return fmt.Errorf("the module's migrations did not create %s; its retained rows stay in %s", table.Name, aside)
		}
		retained, err := c.columnNames(ctx, c.config.Prefix+aside)
		if err != nil {
			return err
		}
		real, err := c.columnNames(ctx, c.config.Prefix+table.Name)
		if err != nil {
			return err
		}
		for _, column := range retained {
			if !slices.Contains(real, column) {
				return fmt.Errorf("the retained rows of %s do not fit the module's table: it has no column %q. They stay in %s; move or drop that column there, then run tenant:migrate again", table.Name, column, aside)
			}
		}
		columns[table.Name] = retained
		moves = append(moves, move{table.Name, aside, table.PrimaryKey})
	}
	tx, err := c.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range moves {
		list := columnsSQL(columns[item.table])
		conversion, err := c.adoptedValues(ctx, item.table, item.aside, columns[item.table])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+c.table(item.table)+" ("+list+") SELECT "+conversion.selected+" FROM "+c.table(item.aside)+" a"); err != nil {
			return errors.Join(fmt.Errorf("the retained rows of %s do not fit the module's table; they stay in %s. Correct them there, then run tenant:migrate again", item.table, item.aside), err)
		}
		if err := conversion.verify(ctx, tx, c, item.table, item.aside, item.key); err != nil {
			return err
		}
	}
	for i := len(moves) - 1; i >= 0; i-- {
		if _, err := tx.ExecContext(ctx, "DROP TABLE "+c.table(moves[i].aside)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+c.table(retainedCopies)+" WHERE name = "+c.placeholder(1), moves[i].table); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// conversion is how a copy's columns move into the real table.
type conversion struct {
	selected  string            // SELECT list over the aside copy, aliased "a"
	expr      map[string]string // a column's converted value
	unchanged map[string]string // per converted column: true when the value kept its meaning
}

// adoptedValues converts a copy's columns into the real table's types. A
// column whose type matches moves as is. On PostgreSQL a copy inferred from
// an archive can hold text where the module has bigint, jsonb or uuid, and
// an INSERT … SELECT has no assignment cast from text to those types: such a
// column is cast explicitly to the real type without its length or
// precision (so the INSERT's own assignment still refuses a value that is
// too long or out of range, instead of truncating it). verify then checks,
// in the same transaction, that every converted value kept its meaning: the
// same text ('007' is not 7, a timestamp without its zone is not
// reinterpreted), the same JSON object keys, or the same value converted
// back. Otherwise the rows do not fit and stay in the aside copy.
func (c connection) adoptedValues(ctx context.Context, table, aside string, columns []string) (conversion, error) {
	out := conversion{expr: map[string]string{}, unchanged: map[string]string{}}
	parts := make([]string, len(columns))
	for i, column := range columns {
		out.expr[column] = "a." + quote(column)
		parts[i] = out.expr[column]
	}
	if c.config.Driver != "PostgreSQL" {
		out.selected = strings.Join(parts, ",")
		return out, nil
	}
	real, err := c.pgColumns(ctx, table)
	if err != nil {
		return out, err
	}
	copied, err := c.pgColumns(ctx, aside)
	if err != nil {
		return out, err
	}
	for i, column := range columns {
		want, have := real[column], copied[column]
		if want.full == have.full {
			continue
		}
		if !validOpaqueType(want.base) || !validOpaqueType(have.full) {
			return out, fmt.Errorf("the module's table %s has column %q of a type the adoption cannot convert to", table, column)
		}
		source := "a." + quote(column)
		out.expr[column] = "CAST(" + source + " AS " + want.base + ")"
		parts[i] = out.expr[column]
		target := "r." + quote(column)
		switch {
		case want.base == "jsonb" || want.base == "json":
			out.unchanged[column] = target + " IS NOT DISTINCT FROM CAST(" + source + " AS " + want.base + ") AND (" + source + " IS NULL OR " +
				want.base + "_typeof(" + target + ") <> 'object' OR (SELECT count(*) FROM json_each(CAST(" + source + " AS json))) = (SELECT count(*) FROM " + want.base + "_each(" + target + ")))"
		case textual(have.base):
			out.unchanged[column] = "CAST(" + target + " AS text) IS NOT DISTINCT FROM CAST(" + source + " AS text)"
		default:
			out.unchanged[column] = "CAST(" + target + " AS " + have.full + ") IS NOT DISTINCT FROM " + source
		}
	}
	out.selected = strings.Join(parts, ",")
	return out, nil
}

func textual(kind string) bool {
	return kind == "text" || kind == "character varying" || kind == "character"
}

// verify refuses the move when a converted value changed its meaning.
func (v conversion) verify(ctx context.Context, tx *sql.Tx, c connection, table, aside string, key []string) error {
	if len(v.unchanged) == 0 {
		return nil
	}
	if len(key) == 0 {
		return fmt.Errorf("the module's table %s has no primary key: its converted retained rows cannot be checked", table)
	}
	var match, checks, names []string
	for _, column := range key {
		match = append(match, "r."+quote(column)+" = "+v.expr[column])
	}
	for _, column := range slices.Sorted(maps.Keys(v.unchanged)) {
		checks = append(checks, "("+v.unchanged[column]+")")
		names = append(names, column)
	}
	query := "SELECT count(*) FROM " + c.table(aside) + " a WHERE NOT EXISTS (SELECT 1 FROM " + c.table(table) + " r WHERE " +
		strings.Join(match, " AND ") + " AND " + strings.Join(checks, " AND ") + ")"
	var changed int64
	if err := tx.QueryRowContext(ctx, query).Scan(&changed); err != nil {
		return errors.Join(fmt.Errorf("the retained rows of %s could not be checked after conversion; they stay in %s", table, aside), err)
	}
	if changed > 0 {
		return fmt.Errorf("the retained rows of %s do not fit the module's table: converting column(s) %s would change %d row(s) (for example '007' into 7, or a time without its zone). They stay in %s; correct them there, then run tenant:migrate again",
			table, strings.Join(names, ", "), changed, aside)
	}
	return nil
}

type pgColumn struct{ full, base string }

// pgColumns reads each column's type with and without its modifier.
func (c connection) pgColumns(ctx context.Context, table string) (map[string]pgColumn, error) {
	rows, err := c.pool.QueryContext(ctx, `SELECT a.attname, format_type(a.atttypid, a.atttypmod), format_type(a.atttypid, NULL) FROM pg_attribute a
 WHERE a.attrelid = $1::regclass AND a.attnum > 0 AND NOT a.attisdropped`, quote(schemaName(c))+"."+quote(c.config.Prefix+table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]pgColumn{}
	for rows.Next() {
		var name string
		var column pgColumn
		if err := rows.Scan(&name, &column.full, &column.base); err != nil {
			return nil, err
		}
		out[name] = column
	}
	return out, rows.Err()
}

// restoreAsides undoes an adoption that stopped when the module has since
// been removed again: its tables are retired, and an aside copy left by the
// failed adoption sits outside every registry. The copy gets its name back
// (and stays a recorded data-only copy), so the store is valid again and the
// rows are carried, counted and purged like any retired table. The empty
// real table the failed adoption created goes first; if it holds rows, both
// are kept and the operator is told.
func (m *Manager) restoreAsides(ctx context.Context, c connection) error {
	for _, name := range m.retired {
		aside, err := asideName(name)
		if err != nil {
			continue
		}
		set, err := c.hasTableOn(ctx, c.pool, aside)
		if err != nil || !set {
			if err != nil {
				return err
			}
			continue
		}
		tx, err := c.pool.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := c.restoreAside(ctx, tx, name, aside); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (c connection) restoreAside(ctx context.Context, tx *sql.Tx, name, aside string) error {
	present, err := c.hasTableOn(ctx, tx, name)
	if err != nil {
		return err
	}
	if present {
		var rows bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(name)+")").Scan(&rows); err != nil {
			return err
		}
		if rows {
			return fmt.Errorf("both %s and its retained copy %s hold rows (an adoption stopped and the module was removed again): move the rows into one of them, then run tenant:migrate", name, aside)
		}
		if _, err := tx.ExecContext(ctx, "DROP TABLE "+c.table(name)); err != nil {
			return err
		}
	}
	if c.config.Driver == "PostgreSQL" {
		var constraint string
		if err := tx.QueryRowContext(ctx, "SELECT conname FROM pg_catalog.pg_constraint WHERE conrelid = $1::regclass AND contype = 'p'", c.table(aside)).Scan(&constraint); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table(aside)+" RENAME CONSTRAINT "+quote(constraint)+" TO "+quote(c.config.Prefix+name+"_pkey")); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table(aside)+" RENAME TO "+quote(c.config.Prefix+name)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+c.table(retainedCopies)+" (name VARCHAR(255) PRIMARY KEY)"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+c.table(retainedCopies)+" (name) VALUES ("+c.placeholder(1)+") ON CONFLICT (name) DO NOTHING", name)
	return err
}
