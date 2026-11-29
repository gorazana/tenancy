package storage

import (
	"context"
	"fmt"
	"strings"
)

type foreignKey struct {
	table, schema string
	tenantPair    bool
}

// A foreign key on an ID alone permits cross-tenant references and cascading
// deletion outside the requested tenant. Require ownership in the constraint
// itself. Landlord references stay logical IDs so isolated stores remain valid.
//
// A retired table (retired is true) may also reference another retired table:
// its module's parents were removed with it. A registered table never may: a
// module cannot be removed while an installed module depends on it.
func (m *Manager) verifyForeignKeys(ctx context.Context, c connection, physical string, retired bool) error {
	keys := map[string]foreignKey{}
	if c.config.Driver == "SQLite" {
		rows, err := c.pool.QueryContext(ctx, "PRAGMA foreign_key_list("+quote(physical)+")")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, seq int
			var table, from, to, onUpdate, onDelete, match string
			if err := rows.Scan(&id, &seq, &table, &from, &to, &onUpdate, &onDelete, &match); err != nil {
				return err
			}
			key := fmt.Sprint(id)
			fk := keys[key]
			fk.table = table
			if from == "tenant_id" && to == "tenant_id" {
				fk.tenantPair = true
			}
			keys[key] = fk
		}
		if err := rows.Err(); err != nil {
			return err
		}
	} else {
		rows, err := c.pool.QueryContext(ctx, `SELECT con.oid::text, nsp.nspname, ref.relname, att.attname, r_att.attname
 FROM pg_constraint con JOIN pg_class ref ON ref.oid = con.confrelid
 JOIN pg_namespace nsp ON nsp.oid = ref.relnamespace
 CROSS JOIN LATERAL unnest(con.conkey, con.confkey) AS pair(attnum, refnum)
 JOIN pg_attribute att ON att.attrelid = con.conrelid AND att.attnum = pair.attnum
 JOIN pg_attribute r_att ON r_att.attrelid = con.confrelid AND r_att.attnum = pair.refnum
 WHERE con.contype = 'f' AND con.conrelid = $1::regclass`, quote(schemaName(c))+"."+quote(physical))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, namespace, table, from, to string
			if err := rows.Scan(&id, &namespace, &table, &from, &to); err != nil {
				return err
			}
			fk := keys[id]
			fk.table = table
			fk.schema = namespace
			if from == "tenant_id" && to == "tenant_id" {
				fk.tenantPair = true
			}
			keys[id] = fk
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, fk := range keys {
		if !strings.HasPrefix(fk.table, c.config.Prefix) {
			return fmt.Errorf("tenant table %s references unregistered table %s", physical, fk.table)
		}
		name := strings.TrimPrefix(fk.table, c.config.Prefix)
		_, ok := m.byName[name]
		if !ok && retired {
			ok = m.retiredSet[name]
		}
		if !ok || fk.schema != "" && fk.schema != schemaName(c) {
			return fmt.Errorf("tenant table %s references landlord or unregistered table %s", physical, fk.table)
		}
		if !fk.tenantPair {
			return fmt.Errorf("tenant foreign key on %s must include tenant_id referencing tenant_id", physical)
		}
	}
	return nil
}
