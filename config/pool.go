package config

import coredatabase "github.com/gorazana/core/database"

// LandlordPool builds Goravel's database.pool block for an application that
// runs Tenancy, from DB_MAX_IDLE_CONNS, DB_MAX_OPEN_CONNS,
// DB_CONN_MAX_IDLE_TIME and DB_CONN_MAX_LIFETIME (moved from core with step
// 15, ADR-23 R49). env is the configuration's Env lookup (key, default).
// Tenancy narrows the pools of tenant connections other than the shared and
// default ones itself (tenancy.pool, TENANT_DB_*).
//
//   - max_idle_conns: idle connections kept; 0 keeps none.
//   - max_open_conns: open connections; at least 1, so never unlimited.
//   - conn_max_idletime: seconds an idle connection is kept; 0 disables.
//   - conn_max_lifetime: seconds a connection may be reused (default 1800);
//     0 disables.
func LandlordPool(env func(key string, def any) any) map[string]any {
	setting := func(key string, def, min int) int { return coredatabase.PoolSetting(env(key, def), def, min) }
	return map[string]any{
		"max_idle_conns":    setting("DB_MAX_IDLE_CONNS", coredatabase.DefaultPoolMaxIdle, 0),
		"max_open_conns":    setting("DB_MAX_OPEN_CONNS", coredatabase.DefaultPoolMaxOpen, 1),
		"conn_max_idletime": setting("DB_CONN_MAX_IDLE_TIME", coredatabase.DefaultPoolIdleTime, 0),
		"conn_max_lifetime": setting("DB_CONN_MAX_LIFETIME", coredatabase.DefaultPoolMaxLifetime, 0),
	}
}
