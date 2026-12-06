// Package profilekey implements the one-time R32.2 workspace preference rename.
package profilekey

import (
	"context"
	"strings"

	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
)

const oldKey = "tenant-profile"
const newKey = "tenancy-profile"

// Rename updates only the references to Tenancy's own profile app in the
// supplied store. Installation migrations already run in a transaction;
// scoped migrations use their selected connection's transaction.
func Rename(ctx context.Context, s schema.Schema, scoped bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o := s.Orm()
	cfg := o.Config()
	namespace := ""
	if cfg.Driver == "PostgreSQL" {
		namespace = cfg.Schema
		if namespace == "" {
			namespace = "public"
		}
	}
	// Unlike HasTable, GetTables preserves an inspection error. A migration
	// may skip an absent table, but must not record success on a failed read.
	tables, err := s.GetTables()
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(tables))
	for _, table := range tables {
		if namespace == "" || table.Schema == namespace {
			present[table.Name] = true
		}
	}
	prefix, identity := "workspace_", "replacement.user_id = previous.user_id"
	if scoped {
		prefix = "member_workspace_"
		identity += " AND replacement.tenant_id = previous.tenant_id"
	}
	physical := func(name string) string {
		table := quote(cfg.Prefix + prefix + name)
		if namespace != "" {
			table = quote(namespace) + "." + table
		}
		return table
	}
	exists := func(name string) bool { return present[cfg.Prefix+prefix+name] }
	apply := func(query orm.Query) error {
		for _, name := range []string{"pins", "visits"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !exists(name) {
				continue
			}
			table := physical(name)
			if _, err := query.Exec("DELETE FROM "+table+" AS previous WHERE previous.app_key = ? AND EXISTS (SELECT 1 FROM "+table+" AS replacement WHERE "+identity+" AND replacement.app_key = ?)", oldKey, newKey); err != nil {
				return err
			}
			if _, err := query.Exec("UPDATE "+table+" SET app_key = ? WHERE app_key = ?", newKey, oldKey); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if exists("settings") {
			oldToken, newToken := `"`+oldKey+`"`, `"`+newKey+`"`
			if _, err := query.Exec("UPDATE "+physical("settings")+" SET settings = REPLACE(settings, ?, ?) WHERE settings LIKE ?", oldToken, newToken, "%"+oldToken+"%"); err != nil {
				return err
			}
		}
		return nil
	}
	o = o.WithContext(ctx)
	if query := o.Query(); query.InTransaction() {
		return apply(query)
	}
	return o.Transaction(apply)
}

func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
