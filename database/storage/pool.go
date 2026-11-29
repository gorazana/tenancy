package storage

import (
	"time"

	"github.com/goravel/framework/contracts/config"

	coredatabase "github.com/gorazana/core/database"
)

// Default limits for tenant connection pools other than the shared/landlord
// connection (PERF-F1). TENANT_DB_MAX_OPEN_CONNS, TENANT_DB_MAX_IDLE_CONNS and
// TENANT_DB_CONN_MAX_IDLE_TIME override them through tenancy.pool.
const (
	DefaultTenantMaxOpen  = 4
	DefaultTenantMaxIdle  = 1
	DefaultTenantIdleTime = 5 * time.Minute
)

// PoolLimits bounds one tenant connection pool: an isolated tenant database,
// a static isolated profile, a backup-verification store or a placement
// server's administrative connection. Every such pool is per name per
// process.
//
// Idle release relies on database/sql's ConnMaxIdleTime cleaner, which closes
// idle connections (the last one included) after IdleTime. A pool is never
// closed to release it: Goravel caches the *gorm.DB and its *sql.DB per
// connection name for the life of the process (connectionToDB), so a closed
// pool would be handed out again on the next resolution.
type PoolLimits struct {
	MaxOpen  int
	MaxIdle  int
	IdleTime time.Duration
	Lifetime time.Duration
}

// PoolLimitsFrom reads tenancy.pool.max_open_conns, max_idle_conns and
// conn_max_idletime (seconds). The lifetime follows the global
// database.pool.conn_max_lifetime (seconds).
func PoolLimitsFrom(cfg config.Config) PoolLimits {
	return PoolLimits{
		MaxOpen:  cfg.GetInt("tenancy.pool.max_open_conns", DefaultTenantMaxOpen),
		MaxIdle:  cfg.GetInt("tenancy.pool.max_idle_conns", DefaultTenantMaxIdle),
		IdleTime: time.Duration(cfg.GetInt("tenancy.pool.conn_max_idletime", int(DefaultTenantIdleTime/time.Second))) * time.Second,
		Lifetime: time.Duration(cfg.GetInt("database.pool.conn_max_lifetime", coredatabase.DefaultPoolMaxLifetime)) * time.Second,
	}.normalized()
}

// normalized is a backstop behind the strict parsing in the tenancy config
// (core/database.PoolSetting, which turns unparsable values into the
// defaults): a non-positive MaxOpen or IdleTime falls back to the default, so
// nothing means "unlimited" or switches idle release off. MaxIdle 0 (keep no
// idle connection) is allowed; a negative one falls back.
func (l PoolLimits) normalized() PoolLimits {
	if l.MaxOpen <= 0 {
		l.MaxOpen = DefaultTenantMaxOpen
	}
	if l.MaxIdle < 0 {
		l.MaxIdle = DefaultTenantMaxIdle
	}
	if l.MaxIdle > l.MaxOpen {
		l.MaxIdle = l.MaxOpen
	}
	if l.IdleTime <= 0 {
		l.IdleTime = DefaultTenantIdleTime
	}
	if l.Lifetime < 0 {
		l.Lifetime = 0
	}
	return l
}

// poolSetter is the part of *sql.DB that sizes a pool.
type poolSetter interface {
	SetMaxOpenConns(int)
	SetMaxIdleConns(int)
	SetConnMaxIdleTime(time.Duration)
	SetConnMaxLifetime(time.Duration)
}

// apply sizes a pool: open first, so database/sql caps idle at the new
// maximum, then idle, idle time and lifetime.
func (l PoolLimits) apply(db poolSetter) {
	db.SetMaxOpenConns(l.MaxOpen)
	db.SetMaxIdleConns(l.MaxIdle)
	db.SetConnMaxIdleTime(l.IdleTime)
	db.SetConnMaxLifetime(l.Lifetime)
}
