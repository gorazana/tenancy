package config

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	contractsconfig "github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/support/path"

	coredatabase "github.com/gorazana/core/database"
)

// Placement is the resolved store configuration. The remaining tenancy
// defaults are computed in the same read-only pass for Apply.
type Placement struct {
	SharedConnection string
	Servers          []map[string]string
	Connections      map[string]map[string]any
	values           map[string]any
}

// Resolve reads configuration and environment without writing to the application.
func Resolve(config contractsconfig.Config) (Placement, error) {
	if config == nil {
		return Placement{}, fmt.Errorf("tenancy configuration is required")
	}
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if host := config.GetString("http.host"); host != "" {
		hosts = append(hosts, host)
	}
	if host := strings.TrimSpace(fmt.Sprint(config.Env("APP_HOST", ""))); host != "" {
		hosts = append(hosts, host)
	}
	if base, err := url.Parse(config.GetString("http.url")); err == nil && base.Hostname() != "" {
		hosts = append(hosts, base.Hostname())
	}
	if extra := strings.TrimSpace(fmt.Sprint(config.Env("TENANT_LANDLORD_DOMAINS", ""))); extra != "" {
		hosts = append(hosts, strings.Split(extra, ",")...)
	}
	shared := strings.TrimSpace(fmt.Sprint(config.Env("TENANT_SHARED_CONNECTION", "")))
	if shared == "" {
		shared = config.GetString("database.default")
	}
	directory := strings.TrimSpace(fmt.Sprint(config.Env("TENANT_LOCK_DIRECTORY", "")))
	if directory == "" {
		directory = path.Storage("framework/tenancy")
	}
	databases := strings.TrimSpace(fmt.Sprint(config.Env("TENANT_DATABASE_DIRECTORY", "")))
	if databases == "" {
		databases = path.Storage("tenants")
	}
	servers, connections := resolveServers(config)
	values := map[string]any{
		"organisation_mode":       deploymentMode(strings.TrimSpace(fmt.Sprint(config.Env("TENANT_ORGANISATION_MODE", "multi"))), defaultPath()),
		"default_organisation_id": int(readDefault(defaultPath())),
		"default_name":            fmt.Sprint(config.Env("TENANT_DEFAULT_NAME", "")),
		"default_host":            fmt.Sprint(config.Env("TENANT_DEFAULT_HOST", "")),
		"default_owner_email":     fmt.Sprint(config.Env("TENANT_DEFAULT_OWNER_EMAIL", "")),
		"install_owner_name":      fmt.Sprint(config.Env("AUTH_SEED_NAME", "Administrator")),
		"install_owner_password":  fmt.Sprint(config.Env("AUTH_SEED_PASSWORD", "")),
		"shared_connection":       shared,
		"lock_directory":          directory,
		// PostgreSQL advisory-lock sessions per process (PERF-004). Each
		// outermost tenant lock holder (a tenant-host request, job or
		// operation) uses one session for its lifetime; locks nested under
		// it share that session. Size max_connections above this plus the
		// landlord and tenant pools of every process. An acquisition that
		// waits longer than lock_wait_seconds for a free session fails with
		// 503. SQLite file locks ignore both settings. The pool keeps up to
		// this many idle sessions (no reconnect churn); they drain after five
		// idle minutes. Default 20 (PERF-F1, was 50).
		"lock_connections":  config.Env("TENANT_LOCK_CONNECTIONS", 20),
		"lock_wait_seconds": config.Env("TENANT_LOCK_WAIT", 10),
		// A separate session budget for background work (job workers,
		// scheduler, outbox relay, console commands), so it cannot drain
		// the web budget above; the advisory pool opens up to both
		// (PERF-F11). A web request waits at most lock_shared_wait_seconds
		// for a tenant held or wanted exclusively (a move, a migration),
		// then answers 503 with Retry-After; it waits without a session.
		"lock_background_connections": config.Env("TENANT_LOCK_BACKGROUND_CONNECTIONS", 5),
		"lock_shared_wait_seconds":    config.Env("TENANT_LOCK_SHARED_WAIT", 3),
		// Pool limits for every tenant connection other than the shared and
		// default ones (PERF-F1): isolated tenant databases, static isolated
		// profiles, backup verification and placement-server admin
		// connections, one pool per name per process. Idle connections close
		// after conn_max_idletime seconds; the lifetime follows
		// database.pool.conn_max_lifetime. Values that do not parse, or are
		// below the minimum (1 open, 0 idle, 1 second), fall back to the
		// defaults (core/database.PoolSetting, as for DB_*). For the
		// per-process sum against PostgreSQL max_connections (the default and
		// a distinct shared connection each count DB_MAX_OPEN_CONNS), see the
		// tenancy README "Connection budget" section.
		"pool": map[string]any{
			"max_open_conns":    coredatabase.PoolSetting(config.Env("TENANT_DB_MAX_OPEN_CONNS", 4), 4, 1),
			"max_idle_conns":    coredatabase.PoolSetting(config.Env("TENANT_DB_MAX_IDLE_CONNS", 1), 1, 0),
			"conn_max_idletime": coredatabase.PoolSetting(config.Env("TENANT_DB_CONN_MAX_IDLE_TIME", 300), 300, 1),
		},
		// How long, in seconds, an unknown tenant host (host_miss_ttl) or an
		// unknown isolated connection name (miss_ttl) is remembered before
		// the landlord is asked again (PERF-F15d). Only "not found" answers
		// are kept, never errors; adding a domain or registering a database
		// in this process drops the entry at once. Another process's
		// addition (tenant:create, another web node) is seen after at most
		// this delay, and only for a name asked for just before. 0 turns the
		// cache off.
		"resolver": map[string]any{
			"miss_ttl":      coredatabase.PoolSetting(config.Env("TENANT_RESOLVER_MISS_TTL", 5), 5, 0),
			"host_miss_ttl": coredatabase.PoolSetting(config.Env("TENANT_HOST_MISS_TTL", 5), 5, 0),
		},
		// Isolated SQLite tenant databases are created here as <uuid>.sqlite.
		"database_directory": databases,
		// Extra PostgreSQL placement servers for isolated tenant databases.
		"servers":          servers,
		"landlord_domains": hosts,
		// Database moves started from the page run as background jobs when a
		// Jobs module is installed (TENANT_BACKGROUND_TRANSFERS, default true).
		"background_transfers": config.Env("TENANT_BACKGROUND_TRANSFERS", true),
		// Storage disk for tenant logos (TENANT_LOGO_DISK, default "local":
		// private storage/app/tenant-logos). Use a shared or object-store disk
		// when several instances serve the platform.
		"logo_disk": config.Env("TENANT_LOGO_DISK", "local"),
	}
	return Placement{SharedConnection: shared, Servers: servers, Connections: connections, values: values}, nil
}

// Apply writes the resolved values using the owner's Configure view.
func Apply(cfg contractsconfig.Config, p Placement) {
	names := make([]string, 0, len(p.Connections))
	for name := range p.Connections {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cfg.Add("database.connections."+name, p.Connections[name])
	}
	cfg.Add("tenancy", p.values)
}

var serverKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// resolveServers reads extra PostgreSQL placement servers for isolated tenant
// databases and resolves an administrative connection profile (tsrv_<key>)
// for each. The main server is always the shared connection's server.
//
//	TENANT_DATABASE_SERVERS=premium,eu
//	TENANT_SERVER_PREMIUM_LABEL="Premium server"
//	TENANT_SERVER_PREMIUM_HOST=… PORT USERNAME PASSWORD
//	TENANT_SERVER_PREMIUM_DATABASE=postgres   (maintenance database)
//	TENANT_SERVER_PREMIUM_SSLMODE=require
func resolveServers(config contractsconfig.Config) ([]map[string]string, map[string]map[string]any) {
	var servers []map[string]string
	connections := map[string]map[string]any{}
	for _, key := range strings.Split(fmt.Sprint(config.Env("TENANT_DATABASE_SERVERS", "")), ",") {
		key = strings.TrimSpace(strings.ToLower(key))
		if key == "" || key == "main" || !serverKey.MatchString(key) {
			continue
		}
		env := func(name, fallback string) string {
			value := strings.TrimSpace(fmt.Sprint(config.Env("TENANT_SERVER_"+strings.ToUpper(strings.ReplaceAll(key, "-", "_"))+"_"+name, fallback)))
			if value == "<nil>" {
				return fallback
			}
			return value
		}
		connection := "tsrv_" + strings.ReplaceAll(key, "-", "_")
		connections[connection] = map[string]any{
			"diagnostic_driver": "postgres",
			"host":              env("HOST", ""), "port": env("PORT", "5432"), "database": env("DATABASE", "postgres"),
			"username": env("USERNAME", ""), "password": env("PASSWORD", ""),
			"sslmode": env("SSLMODE", "disable"), "schema": "public", "prefix": "", "singular": false,
			"via": func() (driver.Driver, error) { return coredatabase.Postgres(connection) },
		}
		label := env("LABEL", "")
		if label == "" {
			label = strings.ToUpper(key[:1]) + key[1:] + " server"
		}
		servers = append(servers, map[string]string{"key": key, "label": label, "connection": connection})
	}
	return servers, connections
}
