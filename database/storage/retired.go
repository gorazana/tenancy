package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	coredatabase "github.com/gorazana/core/database"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"io"
	"slices"
	"strconv"
	"strings"
)

// DeclareRetired names tenant tables that removed modules left behind
// (core/module.RetiredTables), parents before children. No migration creates
// them any more, so a store may or may not hold each one. The registry check
// accepts them, and snapshot, restore and transfer carry their rows as stored
// until module:purge drops them.
func (m *Manager) DeclareRetired(names ...string) error {
	if m.retiredSet == nil {
		m.retiredSet = map[string]bool{}
	}
	for _, name := range names {
		if !identifier.MatchString(name) || reserved[name] {
			return fmt.Errorf("invalid retired tenant table %q", name)
		}
		if _, active := m.byName[name]; active {
			return fmt.Errorf("table %q is both a registered and a retired tenant table", name)
		}
		if m.landlord[name] {
			return fmt.Errorf("table %q is recorded as both a retired tenant table and a landlord table", name)
		}
		if m.retiredSet[name] {
			return fmt.Errorf("retired tenant table %q is declared twice", name)
		}
		m.retiredSet[name] = true
		m.retired = append(m.retired, name)
	}
	return nil
}

// DeclarePurged names tenant tables module:purge removed
// (core/module.PurgedTables). No store may hold them, so the registry check
// still refuses one that reappears. A backup taken before the purge lists
// them: restore accepts that archive and skips those tables, so the purged
// rows do not come back.
func (m *Manager) DeclarePurged(names ...string) error {
	if m.purgedSet == nil {
		m.purgedSet = map[string]bool{}
	}
	for _, name := range names {
		if !identifier.MatchString(name) || reserved[name] || m.landlord[name] || m.retiredSet[name] || m.purgedSet[name] {
			return fmt.Errorf("invalid purged tenant table %q", name)
		}
		if _, active := m.byName[name]; active {
			return fmt.Errorf("table %q is both a registered and a purged tenant table", name)
		}
		m.purgedSet[name] = true
		m.purged = append(m.purged, name)
	}
	return nil
}

// verifyRetired checks what carrying a retired table needs: a primary key for
// a stable row order, and foreign keys that keep tenant ownership inside the
// constraint and point only at tables that travel with it.
func (m *Manager) verifyRetired(ctx context.Context, c connection, physical, name string) error {
	keys, err := c.primaryKeys(ctx, physical)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return fmt.Errorf("retired tenant table %s has no primary key and cannot be carried", name)
	}
	return m.verifyForeignKeys(ctx, c, physical, true)
}

// A retired table has no migration, so a store that must receive an
// organisation's retired rows (a transfer or restore target) may lack it.
// Tenancy then creates a data-only copy: the columns, their types,
// nullability and the primary key. Defaults, identity or serial sequences,
// secondary indexes and foreign keys are not recreated. Such a copy keeps the
// rows intact for a later purge, transfer or snapshot, but it is not the
// module's own schema; each one is recorded in the store's
// tenant_retained_copies table so later tooling can tell.
const retainedCopies = "tenant_retained_copies"

// opaqueColumn is one physical column of a retired table.
type opaqueColumn struct {
	name    string
	kind    string // engine type as its catalogue prints it; may be empty on SQLite
	notNull bool
}

// validOpaqueType reports whether a type name, from a store's catalogue or
// from an archive, may be written into a CREATE TABLE (core/database
// ValidColumnType: a closed shape without constraint keywords).
func validOpaqueType(kind string) bool { return coredatabase.ValidColumnType(kind) }

func (c connection) hasTableOn(ctx context.Context, q querier, name string) (bool, error) {
	var exists bool
	var err error
	if c.config.Driver == "SQLite" {
		err = q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)", c.config.Prefix+name).Scan(&exists)
	} else {
		err = q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema = $1 AND table_name = $2 AND table_type = 'BASE TABLE')", schemaName(c), c.config.Prefix+name).Scan(&exists)
	}
	return exists, err
}

// retiredTablesOn describes the retired tables this store holds, in declared
// order (parents first), with the columns and primary key it observes.
func (m *Manager) retiredTablesOn(ctx context.Context, q querier, c connection) ([]tenancycontracts.TenantTableDefinition, error) {
	var out []tenancycontracts.TenantTableDefinition
	for _, name := range m.retired {
		present, err := c.hasTableOn(ctx, q, name)
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		table, err := c.retiredDefinition(ctx, q, name)
		if err != nil {
			return nil, err
		}
		out = append(out, table)
	}
	return c.parentsFirst(ctx, q, out)
}

// parentsFirst orders retired tables so that every table follows the retired
// tables it references. The declared order is parents-first only within one
// module; modules are recorded by key, and a removed module may reference
// another removed module's table. Declared order breaks ties, and is the
// fallback for tables that reference each other in a cycle.
func (c connection) parentsFirst(ctx context.Context, q querier, tables []tenancycontracts.TenantTableDefinition) ([]tenancycontracts.TenantTableDefinition, error) {
	if len(tables) < 2 {
		return tables, nil
	}
	present := map[string]bool{}
	for _, table := range tables {
		present[table.Name] = true
	}
	needs := map[string][]string{}
	for _, table := range tables {
		referenced, err := c.referencedOn(ctx, q, table.Name)
		if err != nil {
			return nil, err
		}
		for _, name := range referenced {
			if present[name] && name != table.Name {
				needs[table.Name] = append(needs[table.Name], name)
			}
		}
	}
	placed := map[string]bool{}
	ordered := make([]tenancycontracts.TenantTableDefinition, 0, len(tables))
	for len(ordered) < len(tables) {
		progressed := false
		for _, table := range tables {
			if placed[table.Name] || slices.ContainsFunc(needs[table.Name], func(name string) bool { return !placed[name] }) {
				continue
			}
			placed[table.Name], progressed = true, true
			ordered = append(ordered, table)
		}
		if !progressed {
			// A cycle has no parents-first order. An installed module may
			// have one and keep it after removal, so the tables are carried
			// in declared order, as they were while the module was installed.
			for _, table := range tables {
				if !placed[table.Name] {
					ordered = append(ordered, table)
				}
			}
			break
		}
	}
	return ordered, nil
}

// referencedOn lists the tables a table's foreign keys point at, unprefixed.
func (c connection) referencedOn(ctx context.Context, q querier, name string) ([]string, error) {
	physical := c.config.Prefix + name
	var rows *sql.Rows
	var err error
	if c.config.Driver == "SQLite" {
		rows, err = q.QueryContext(ctx, "SELECT DISTINCT \"table\" FROM pragma_foreign_key_list("+c.placeholder(1)+")", physical)
	} else {
		rows, err = q.QueryContext(ctx, `SELECT DISTINCT ref.relname FROM pg_constraint con JOIN pg_class ref ON ref.oid = con.confrelid
 WHERE con.contype = 'f' AND con.conrelid = $1::regclass`, quote(schemaName(c))+"."+quote(physical))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var referenced string
		if err := rows.Scan(&referenced); err != nil {
			return nil, err
		}
		out = append(out, strings.TrimPrefix(referenced, c.config.Prefix))
	}
	return out, rows.Err()
}

func (c connection) retiredDefinition(ctx context.Context, q querier, name string) (tenancycontracts.TenantTableDefinition, error) {
	table := tenancycontracts.TenantTableDefinition{Name: name, Retired: true}
	columns, err := c.columnNamesOn(ctx, q, c.config.Prefix+name)
	if err != nil {
		return table, err
	}
	keys, err := c.primaryKeysOn(ctx, q, c.config.Prefix+name)
	if err != nil {
		return table, err
	}
	table.Columns, table.PrimaryKey = columns, keys
	stored, err := c.opaqueColumnsOn(ctx, q, name)
	if err != nil {
		return table, err
	}
	// Types are recorded only when every one of them can be written back.
	// A table with a type outside the grammar (a user-defined type, a quoted
	// name) is still carried; a store that lacks it then takes its copy's
	// types from the values instead.
	recordable := true
	for _, column := range stored {
		recordable = recordable && validOpaqueType(column.kind)
	}
	if recordable {
		table.Engine = c.config.Driver
		for _, column := range stored {
			table.ColumnTypes = append(table.ColumnTypes, tenancycontracts.TenantColumnType{Name: column.name, Type: coredatabase.NormalizeColumnType(column.kind), NotNull: column.notNull})
		}
	}
	return table, validRetiredDefinition(table)
}

// recordedColumns returns the column types a definition recorded for this
// engine, in the definition's column order. ok is false when it recorded
// none, or recorded them on another engine.
func recordedColumns(table tenancycontracts.TenantTableDefinition, driver string) ([]opaqueColumn, bool) {
	if table.Engine != driver || len(table.ColumnTypes) != len(table.Columns) {
		return nil, false
	}
	columns := make([]opaqueColumn, len(table.Columns))
	for i, name := range table.Columns {
		recorded := table.ColumnTypes[i]
		if recorded.Name != name || !validOpaqueType(recorded.Type) {
			return nil, false
		}
		columns[i] = opaqueColumn{name: name, kind: recorded.Type, notNull: recorded.NotNull}
	}
	return columns, true
}

// typeFamily groups PostgreSQL types whose values pass between each other
// unchanged: the integers, the character types, the two timestamps.
func typeFamily(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	base, _, _ := strings.Cut(kind, "(")
	base = strings.TrimSpace(base)
	switch {
	case base == "smallint" || base == "integer" || base == "bigint":
		return "integer"
	case base == "text" || base == "character varying" || base == "character":
		return "text"
	case strings.HasPrefix(kind, "timestamp"):
		return "timestamp"
	case base == "numeric":
		return "numeric"
	}
	return kind
}

// conflictingType names the first column whose type differs in kind between
// two real tables on PostgreSQL ("" when none does). It is asked only when
// rows are about to be carried and neither table is a data-only copy: a
// copy's types may have been guessed from values, and there the engine and
// the transfer's digest decide value by value. SQLite does not enforce
// declared types, so nothing is compared there.
func conflictingType(driver string, a, b []opaqueColumn) string {
	if driver != "PostgreSQL" {
		return ""
	}
	families := map[string]string{}
	for _, column := range b {
		families[column.name] = typeFamily(column.kind)
	}
	for _, column := range a {
		if other, ok := families[column.name]; ok && other != typeFamily(column.kind) {
			return column.name
		}
	}
	return ""
}

// restoreConflict names the first column, among those whose type is known
// on both sides, where restoring into a real PostgreSQL table could change a
// value ("" when none). It accepts the same type or a true widening (see
// widens); another numeric scale or timestamp kind is refused by name before
// anything is written. It is the early, readable refusal: the read-back
// comparison in importTable is what guarantees nothing is converted
// silently, on both engines and when a side's types are unknown.
func restoreConflict(driver string, archived, stored []opaqueColumn) string {
	if driver != "PostgreSQL" {
		return ""
	}
	targets := map[string]string{}
	for _, column := range stored {
		// A type outside the grammar (a domain, a user-defined type) cannot
		// be reasoned about here; the read-back comparison covers it.
		if validOpaqueType(column.kind) {
			targets[column.name] = coredatabase.NormalizeColumnType(column.kind)
		}
	}
	for _, column := range archived {
		to, ok := targets[column.name]
		if from := coredatabase.NormalizeColumnType(column.kind); ok && from != to && !widens(from, to) {
			return column.name
		}
	}
	return ""
}

var integerWidth = map[string]int{"smallint": 2, "integer": 4, "bigint": 8}

// modifier splits a normalised type into its name and numeric modifier:
// "numeric(10,2)" gives "numeric", [10 2]; "timestamp(0) without time zone"
// gives "timestamp without time zone", [0]; "text" gives "text", nil.
func modifier(kind string) (string, []int) {
	open, close := strings.Index(kind, "("), strings.Index(kind, ")")
	if open < 0 || close < open {
		return kind, nil
	}
	var numbers []int
	for _, part := range strings.Split(kind[open+1:close], ",") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return kind, nil
		}
		numbers = append(numbers, n)
	}
	return kind[:open] + kind[close+1:], numbers
}

// widens reports whether every value of type from is stored unchanged in to
// (both normalised PostgreSQL types).
func widens(from, to string) bool {
	fromName, fromMod := modifier(from)
	toName, toMod := modifier(to)
	_, fromInteger := integerWidth[fromName]
	switch {
	case fromInteger && integerWidth[toName] >= integerWidth[fromName]:
		return true
	case fromInteger && toName == "numeric":
		// Unconstrained, or scale 0 with room for the integer's digits.
		digits := map[string]int{"smallint": 5, "integer": 10, "bigint": 19}[fromName]
		return len(toMod) == 0 || (len(toMod) <= 2 && (len(toMod) == 1 || toMod[1] == 0) && toMod[0] >= digits)
	case fromName == "numeric" && toName == "numeric":
		if len(toMod) == 0 {
			return true // unconstrained numeric keeps any precision and scale
		}
		if len(fromMod) == 0 {
			return false
		}
		scale := func(mod []int) int {
			if len(mod) == 2 {
				return mod[1]
			}
			return 0
		}
		// The same scale, and at least as many digits before the point.
		return scale(toMod) == scale(fromMod) && toMod[0]-scale(toMod) >= fromMod[0]-scale(fromMod)
	case strings.HasPrefix(fromName, "timestamp") && fromName == toName:
		// The same zone kind with equal or finer fractional seconds; no
		// modifier is the finest (microseconds).
		return len(toMod) == 0 || (len(fromMod) == 1 && toMod[0] >= fromMod[0])
	case fromName == "text" || fromName == "character varying" || fromName == "character":
		// Into text or character varying of any length: a value that does
		// not fit a limit is refused by the engine, never shortened.
		return toName == "text" || toName == "character varying"
	}
	return false
}

// isRetainedCopy reports whether this store holds the table as a data-only copy.
func (c connection) isRetainedCopy(ctx context.Context, q querier, name string) (bool, error) {
	copies, err := c.retainedCopiesOn(ctx, q)
	return slices.Contains(copies, name), err
}

// validRetiredDefinition is the shape every carried retired table needs,
// whether a store or an archive describes it.
func validRetiredDefinition(table tenancycontracts.TenantTableDefinition) error {
	columns := map[string]bool{}
	for _, column := range table.Columns {
		if !identifier.MatchString(column) || columns[column] {
			return fmt.Errorf("retired tenant table %s has an invalid or repeated column %q", table.Name, column)
		}
		columns[column] = true
	}
	if !columns["tenant_id"] {
		return fmt.Errorf("retired tenant table %s has no tenant_id column", table.Name)
	}
	if len(table.PrimaryKey) == 0 {
		return fmt.Errorf("retired tenant table %s has no primary key and cannot be carried", table.Name)
	}
	keys := map[string]bool{}
	for _, column := range table.PrimaryKey {
		if !columns[column] || keys[column] {
			return fmt.Errorf("retired tenant table %s has an invalid primary key", table.Name)
		}
		keys[column] = true
	}
	return nil
}

// carriedOn lists every table whose rows belong to an organisation in this
// store: the registered tables, then the retired tables it holds. Deleting
// runs over it in reverse, so retired children go before their parents and
// before any registered table they reference.
func (m *Manager) carriedOn(ctx context.Context, q querier, c connection) ([]tenancycontracts.TenantTableDefinition, error) {
	retired, err := m.retiredTablesOn(ctx, q, c)
	if err != nil {
		return nil, err
	}
	active, err := m.activeTables(ctx, c)
	if err != nil {
		return nil, err
	}
	return append(active, retired...), nil
}

func (m *Manager) carried(ctx context.Context, c connection) ([]tenancycontracts.TenantTableDefinition, error) {
	return m.carriedOn(ctx, c.pool, c)
}

func sameColumns(a, b tenancycontracts.TenantTableDefinition) bool {
	if len(a.Columns) != len(b.Columns) {
		return false
	}
	for _, column := range a.Columns {
		if !slices.Contains(b.Columns, column) {
			return false
		}
	}
	x, y := slices.Clone(a.PrimaryKey), slices.Clone(b.PrimaryKey)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func (c connection) hasRows(ctx context.Context, q querier, table string, tenantID uint) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+c.table(table)+" WHERE tenant_id = "+c.placeholder(1)+")", tenantID).Scan(&exists)
	return exists, err
}

// opaqueColumnsOn reads the physical columns of a retired table in column order.
func (c connection) opaqueColumnsOn(ctx context.Context, q querier, name string) ([]opaqueColumn, error) {
	physical := c.config.Prefix + name
	var out []opaqueColumn
	if c.config.Driver == "SQLite" {
		rows, err := q.QueryContext(ctx, "PRAGMA table_info("+quote(physical)+")")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var cid, notnull, pk int
			var column, kind string
			var def any
			if err := rows.Scan(&cid, &column, &kind, &notnull, &def, &pk); err != nil {
				return nil, err
			}
			out = append(out, opaqueColumn{name: column, kind: kind, notNull: notnull != 0})
		}
		return out, rows.Err()
	}
	rows, err := q.QueryContext(ctx, `SELECT a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull FROM pg_attribute a
 WHERE a.attrelid = $1::regclass AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, quote(schemaName(c))+"."+quote(physical))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var column opaqueColumn
		if err := rows.Scan(&column.name, &column.kind, &column.notNull); err != nil {
			return nil, err
		}
		out = append(out, column)
	}
	return out, rows.Err()
}

// createOpaque creates a data-only copy of a retired table inside tx and
// records it. Both statements roll back with the caller's transaction.
func createOpaque(ctx context.Context, tx *sql.Tx, c connection, table tenancycontracts.TenantTableDefinition, columns []opaqueColumn) error {
	if err := validRetiredDefinition(table); err != nil {
		return err
	}
	if len(columns) != len(table.Columns) {
		return fmt.Errorf("retired tenant table %s cannot be created: its column description is incomplete", table.Name)
	}
	parts := make([]string, 0, len(columns)+1)
	for i, column := range columns {
		if column.name != table.Columns[i] || !validOpaqueType(column.kind) {
			return fmt.Errorf("retired tenant table %s cannot be created: column %q has an unsupported description", table.Name, column.name)
		}
		part := quote(column.name)
		if column.kind != "" {
			part += " " + column.kind
		}
		if column.notNull || slices.Contains(table.PrimaryKey, column.name) {
			part += " NOT NULL"
		}
		parts = append(parts, part)
	}
	parts = append(parts, "PRIMARY KEY ("+columnsSQL(table.PrimaryKey)+")")
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+c.table(table.Name)+" ("+strings.Join(parts, ",")+")"); err != nil {
		return fmt.Errorf("create retained copy of %s: %w", table.Name, err)
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+c.table(retainedCopies)+" (name VARCHAR(255) PRIMARY KEY)"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+c.table(retainedCopies)+" (name) VALUES ("+c.placeholder(1)+") ON CONFLICT (name) DO NOTHING", table.Name)
	return err
}

// RetainedCopies lists the retired tables this store holds as data-only
// copies (see retainedCopies). A store that never received one has no record.
func (m *Manager) RetainedCopies(ctx context.Context, name string) ([]string, error) {
	c, err := m.connection(name)
	if err != nil {
		return nil, err
	}
	return c.retainedCopiesOn(ctx, c.pool)
}

func (c connection) retainedCopiesOn(ctx context.Context, q querier) ([]string, error) {
	present, err := c.hasTableOn(ctx, q, retainedCopies)
	if err != nil || !present {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, "SELECT name FROM "+c.table(retainedCopies)+" ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// errOpaqueKinds reports values whose kinds give no usable column type. The
// row count is still returned with it.
var errOpaqueKinds = errors.New("a retained copy cannot be created from these values")

// inferOpaque derives column types for a retired table from the typed values
// of an archive, which carries no engine schema. Each column takes the type
// of the values it holds; a column holding only nulls becomes text.
//
// It is the fallback for an archive that recorded no column types for this
// engine (one taken while the module was installed, or on another engine).
// What it cannot know, it does not invent: on SQLite a column holding only
// nulls stays untyped, so later organisations keep their own value types.
// PostgreSQL needs a type, so such a column becomes text there, and a later
// organisation whose values are not text is refused by the type check
// rather than converted.
func inferOpaque(ctx context.Context, source tenancycontracts.TenantRestoreSource, table tenancycontracts.TenantTableDefinition, driver string) ([]opaqueColumn, int64, error) {
	stream, err := source.OpenTable(ctx, table.Name)
	if err != nil {
		return nil, 0, err
	}
	defer stream.Close()
	kinds := make([]map[string]bool, len(table.Columns))
	for i := range kinds {
		kinds[i] = map[string]bool{}
	}
	decoder := json.NewDecoder(stream)
	var rows int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		var row []tenancycontracts.TenantSnapshotValue
		err := decoder.Decode(&row)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		if len(row) != len(table.Columns) {
			return nil, 0, errors.New("restore row has invalid columns")
		}
		for i, value := range row {
			if value.Kind != "null" {
				kinds[i][value.Kind] = true
			}
		}
		rows++
	}
	types := map[string]map[string]string{
		"PostgreSQL": {"text": "text", "bytes": "bytea", "int": "bigint", "float": "double precision", "bool": "boolean", "time": "timestamp with time zone"},
		"SQLite":     {"text": "TEXT", "bytes": "BLOB", "int": "INTEGER", "float": "REAL", "bool": "BOOLEAN", "time": "DATETIME"},
	}[driver]
	columns := make([]opaqueColumn, len(table.Columns))
	for i, name := range table.Columns {
		column := opaqueColumn{name: name}
		switch {
		case len(kinds[i]) == 0 && driver == "SQLite":
			column.kind = ""
		case len(kinds[i]) == 0:
			column.kind = types["text"]
		case len(kinds[i]) == 1:
			for kind := range kinds[i] {
				column.kind = types[kind]
			}
			if column.kind == "" {
				return nil, rows, fmt.Errorf("%w: retained table %s, column %q holds an unsupported value kind", errOpaqueKinds, table.Name, name)
			}
		case len(kinds[i]) == 2 && kinds[i]["int"] && kinds[i]["float"]:
			column.kind = types["float"]
		case driver == "SQLite":
			// SQLite stores each value with its own type in an untyped column.
			column.kind = ""
		default:
			return nil, rows, fmt.Errorf("%w: retained table %s, column %q holds values of several kinds", errOpaqueKinds, table.Name, name)
		}
		columns[i] = column
	}
	return columns, rows, nil
}
