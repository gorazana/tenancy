package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/module"
)

type Manager struct {
	landlord   map[string]bool
	database   orm.Orm
	schema     schema.Schema
	config     config.Config
	shared     string
	migrations []ownedMigration
	tables     []string
	byName     map[string]string
	// retired lists tenant tables of removed modules, parents first. They
	// have no migration: a store may hold them or not (retired.go).
	retired    []string
	retiredSet map[string]bool
	// purged names tables module:purge removed; archives may still list them.
	purged    []string
	purgedSet map[string]bool
	locks     *Locks
	// connectionMu guards flights and publishing; it is held only
	// for map updates, never while a connection is opened (PERF-F15d).
	// connections is an immutable snapshot replaced (copy on write) under
	// it, so cached lookups read it without any lock (PERF-F15c).
	connectionMu sync.Mutex
	connections  atomic.Pointer[map[string]connection]
	// flights holds the build in progress for each name, so concurrent
	// first users of a name share one build (single flight). forget()
	// marks a running build as forgotten so it is not published; no state
	// is kept per name once a build ends.
	flights map[string]*connectionBuild
	// misses remembers names the resolver did not find (PERF-F15d).
	misses  *missCache
	resolve func(ctx context.Context, name string) (bool, error)
	// tenantPool sizes every resolved connection other than the shared and
	// default ones (PERF-F1); defaultName is database.default.
	tenantPool  PoolLimits
	defaultName string
	// tune replaces tenantPool.apply in tests; nil means the default.
	tune func(name string, db poolSetter)
	// scoped is core's scoped-migration runner for one store
	// (database.MigrateScoped, ADR-23 R48); SetScopedMigrator installs it.
	scoped ScopedMigrator
	// forgetScoped is core's database.ForgetScoped for one store (ADR-23 R61.3);
	// SetScopedForgetter installs it.
	forgetScoped ScopedForgetter
}

// ScopedMigrator applies the registered scoped migrations a store does not
// record yet, and runs the reapply signatures again although recorded
// (core's database.MigrateScoped bound to the application, ADR-23 R61.7.3).
// Tenancy never calls a ScopedMigration.Up itself.
type ScopedMigrator func(ctx context.Context, store coretenancy.Store, reapply ...string) error

// SetScopedMigrator installs core's runner; without one Prepare fails.
func (m *Manager) SetScopedMigrator(migrate ScopedMigrator) { m.scoped = migrate }

// ScopedForgetter deletes signatures from a store's core_scoped_migrations
// (core's database.ForgetScoped bound to the application). Tenancy never
// writes that table itself (ADR-23 R61.3).
type ScopedForgetter func(ctx context.Context, store coretenancy.Store, signatures ...string) error

// SetScopedForgetter installs core's ForgetScoped; without one a purge that
// would drop tables fails.
func (m *Manager) SetScopedForgetter(forget ScopedForgetter) { m.forgetScoped = forget }

// testScopedForgetter gives a manager built by a test its forgetter (nil in
// production: the provider installs core's).
var testScopedForgetter func(*Manager) ScopedForgetter

// testScopedMigrator gives a manager built by a test its runner (a seam for
// tests, nil in production: the provider installs core's).
var testScopedMigrator func(*Manager) ScopedMigrator

// scopedMigrations is the store-level table core's runner records applied
// scoped migrations in (ADR-23 R48, R61.2). It has no tenant_id: it describes
// the store, not a tenant, so it is never carried as tenant data. Tenancy
// only reads it.
const scopedMigrations = coredatabase.ScopedMigrationsTable

type connection struct {
	pool   *sql.DB
	config database.Config
}

// connectionBuild is one build of a named connection shared by every caller
// that asked for the name while it ran. result and err are written by the
// leader before done is closed and only read after it. forgotten is set by
// forget() and read by publish(), both under connectionMu.
type connectionBuild struct {
	done      chan struct{}
	result    connection
	err       error
	forgotten bool
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var connectionName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// Reserved names belong to the landlord or the framework, never a tenant store.
var reserved = map[string]bool{
	"sessions":   true,
	"migrations": true, scopedMigrations: true, "tenant_storage_identity": true, "tenant_retained_copies": true, "jobs": true, "failed_jobs": true, "job_batches": true,
	"tenants": true, "tenant_domains": true, "tenant_restore_claims": true,
	"tenant_landlord_access": true, "tenant_tiers": true, "tenant_memberships": true, "tenant_users": true, "tenant_transfers": true, "tenant_database_claims": true, "tenant_profiles": true, "tenant_databases": true, "tenant_tier_servers": true,
}

// DeclareLandlord names landlord tables other modules own that carry a
// tenant_id column (execution metadata, never tenant business data). They
// are skipped by the shared-store check and can never be tenant tables.
func (m *Manager) DeclareLandlord(names ...string) error {
	if m.landlord == nil {
		m.landlord = map[string]bool{}
	}
	for _, name := range names {
		if !identifier.MatchString(name) {
			return fmt.Errorf("invalid landlord table %q", name)
		}
		if _, tenant := m.byName[name]; tenant {
			return fmt.Errorf("table %q is registered as both a tenant and a landlord table", name)
		}
		if m.retiredSet[name] {
			return fmt.Errorf("table %q is recorded as both a retired tenant table and a landlord table", name)
		}
		m.landlord[name] = true
	}
	return nil
}

type ownedMigration struct {
	coredatabase.ScopedMigration
	owner string
}

// NewManager reads only the owning application's declared tables and scoped
// migration contributions. Column/key metadata belongs to the selected store.
func NewManager(database orm.Orm, schemas schema.Schema, cfg config.Config, registry *module.Registry) (*Manager, error) {
	if err := registry.Err(); err != nil {
		return nil, err
	}
	m, err := newManager(database, schemas, cfg)
	if err != nil {
		return nil, err
	}
	installation := map[string]string{}
	signatures := map[string]bool{}
	for _, mod := range registry.Modules() {
		manifest := mod.Manifest()
		for _, name := range manifest.Storage.Scoped {
			if !identifier.MatchString(name) || reserved[name] || m.byName[name] != "" || installation[name] != "" {
				return nil, fmt.Errorf("invalid or duplicate tenant table %q", name)
			}
			m.tables = append(m.tables, name)
			m.byName[name] = manifest.Key
		}
		for _, name := range manifest.Storage.Installation {
			if m.byName[name] != "" || installation[name] != "" {
				return nil, fmt.Errorf("duplicate installation table %q", name)
			}
			installation[name] = manifest.Key
			if err := m.DeclareLandlord(name); err != nil {
				return nil, err
			}
		}
		for _, migration := range coredatabase.ScopedMigrations.ByOwner(registry, manifest.Key) {
			if migration.Signature == "" || signatures[migration.Signature] || migration.Up == nil {
				return nil, fmt.Errorf("invalid or duplicate tenant migration %q", migration.Signature)
			}
			signatures[migration.Signature] = true
			m.migrations = append(m.migrations, ownedMigration{migration, manifest.Key})
		}
	}
	for _, retained := range coredatabase.RetainedData.All(registry) {
		for _, name := range retained.Installation {
			if retained.Purged {
				continue
			}
			if owner := installation[name]; owner != "" && owner != retained.Module {
				return nil, fmt.Errorf("retained installation table %q belongs to another module", name)
			}
			if err := m.DeclareLandlord(name); err != nil {
				return nil, err
			}
		}
		for _, name := range retained.Scoped {
			if owner := m.byName[name]; owner != "" {
				if owner != retained.Module {
					return nil, fmt.Errorf("retained scoped table %q belongs to another module", name)
				}
				continue // reinstalled tables are active, and can be adopted.
			}
			if retained.Purged {
				err = m.DeclarePurged(name)
			} else {
				err = m.DeclareRetired(name)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}

func newManager(database orm.Orm, schemas schema.Schema, cfg config.Config) (*Manager, error) {
	if database == nil || schemas == nil || cfg == nil {
		return nil, errors.New("tenant database, schema and configuration are required")
	}
	m := &Manager{database: database, schema: schemas, config: cfg, shared: cfg.GetString("tenancy.shared_connection", cfg.GetString("database.default")), byName: map[string]string{}, tenantPool: PoolLimitsFrom(cfg), defaultName: cfg.GetString("database.default"),
		flights: map[string]*connectionBuild{}, misses: newMissCache(MissTTLFrom(cfg), defaultMissSize)}
	if err := m.validateConnection(m.shared); err != nil {
		return nil, err
	}
	locks, err := NewLocks(database, cfg.GetString("tenancy.lock_directory", filepath.Join("storage", "framework", "tenancy")), LockLimitsFrom(cfg))
	if err != nil {
		return nil, err
	}
	m.locks = locks
	if testScopedMigrator != nil {
		m.scoped = testScopedMigrator(m)
	}
	if testScopedForgetter != nil {
		m.forgetScoped = testScopedForgetter(m)
	}
	return m, nil
}

func (m *Manager) SharedConnection() string { return m.shared }

// Engine reports a configured connection's engine, "SQLite" or "PostgreSQL".
// It opens the connection, so unreachable profiles return an error. Goravel can
// panic while building an incomplete profile, so that is reported as an error too.
func (m *Manager) Engine(name string) (engine string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			engine, err = "", fmt.Errorf("tenant connection %q is unavailable: %v", name, recovered)
		}
	}()
	c, err := m.connection(name)
	if err != nil {
		return "", err
	}
	return c.config.Driver, nil
}

// SetResolver lets the manager register a recorded tenant database's
// connection on first use, e.g. one another process created. It answers
// whether the name is a recorded database (registering its profile through
// core/database.AddConnection) and an error when the landlord could not be
// asked. It runs outside every lock, once per build (single flight); the
// context it gets is not a caller's, so it should bound its own wait.
func (m *Manager) SetResolver(resolve func(ctx context.Context, name string) (bool, error)) {
	m.resolve = resolve
}

// clearMiss forgets a cached resolver miss for name: call it when a profile
// for name is registered, so the name is reachable at once.
func (m *Manager) clearMiss(name string) {
	if m != nil {
		m.misses.Forget(name)
	}
}

// validateConnection checks a profile exists, registering a recorded one on
// first use. Profile reads share the core connection lock with runtime
// registration (PA-03); profiles are immutable once added. A registered
// profile always wins over a cached miss. A name the resolver did not find
// is remembered for tenancy.resolver.miss_ttl seconds; a resolver error is
// never remembered and reads as unavailable (503).
func (m *Manager) validateConnection(name string) error {
	if !connectionName.MatchString(name) {
		return fmt.Errorf("tenant connection %q is not configured", name)
	}
	if coredatabase.HasConnection(m.config, name) {
		return nil
	}
	if m.resolve == nil {
		return fmt.Errorf("tenant connection %q is not configured", name)
	}
	if m.misses.Hit(name) {
		return fmt.Errorf("tenant connection %q is not configured", name)
	}
	gen := m.misses.Gen()
	found, err := m.resolve(context.Background(), name)
	if err != nil {
		return errs.Wrap(fmt.Errorf("resolve tenant connection %q: %w", name, err), errs.Unavailable, "tenancy.store.unavailable")
	}
	if !found {
		m.misses.Add(name, gen)
	}
	if !coredatabase.HasConnection(m.config, name) {
		return fmt.Errorf("tenant connection %q is not configured", name)
	}
	return nil
}

// pooled reports whether a connection gets the tenant pool limits: every
// name except the shared connection and database.default (isolated tenant
// databases, static isolated profiles, backup-verification stores and
// placement-server administrative connections).
func (m *Manager) pooled(name string) bool {
	return name != m.shared && name != m.defaultName
}

// cachedConnection is the built connection of name from the current
// snapshot, without taking any lock.
func (m *Manager) cachedConnection(name string) (connection, bool) {
	snapshot := m.connections.Load()
	if snapshot == nil {
		return connection{}, false
	}
	cached, ok := (*snapshot)[name]
	return cached, ok
}

// publishConnections replaces the snapshot with a copy of it changed by
// edit. The caller holds m.connectionMu.
func (m *Manager) publishConnections(edit func(map[string]connection)) {
	next := map[string]connection{}
	if current := m.connections.Load(); current != nil {
		maps.Copy(next, *current)
	}
	edit(next)
	m.connections.Store(&next)
}

// connection returns a named connection for callers without a request
// context (Engine, Prepare, Pending, Identity, provisioning, transfers).
func (m *Manager) connection(name string) (connection, error) {
	return m.connectionCtx(context.Background(), name)
}

// connectionCtx returns the named connection, building it on first use.
//
// A connection already built reads no configuration and takes no lock:
// profiles are never repointed, and forget() is the only way a name leaves
// the snapshot (PERF-F15c). A first use builds the connection outside the
// manager lock (PERF-F15d): concurrent callers of the same name share one
// build, including its resolver query; different names build in parallel
// as far as the manager is concerned. Goravel itself still builds a
// connection (gorm.Open and Ping) under core/database's LockConnections and
// its own per-name lock, and database.Scoped opens a store under LockConnections on
// first use, so a slow first PostgreSQL connect (up to connect_timeout) can still
// delay other tenants' requests there. That is the remaining limit.
//
// A caller waiting for another caller's build stops waiting when ctx ends;
// the build itself continues and is published for later callers.
func (m *Manager) connectionCtx(ctx context.Context, name string) (connection, error) {
	if cached, ok := m.cachedConnection(name); ok {
		return cached, nil
	}
	m.connectionMu.Lock()
	if cached, ok := m.cachedConnection(name); ok {
		m.connectionMu.Unlock()
		return cached, nil
	}
	if b, ok := m.flights[name]; ok {
		m.connectionMu.Unlock()
		select {
		case <-b.done:
			return b.result, b.err
		case <-ctx.Done():
			return connection{}, ctx.Err()
		}
	}
	b := &connectionBuild{done: make(chan struct{})}
	m.flights[name] = b
	m.connectionMu.Unlock()
	m.lead(name, b)
	return b.result, b.err
}

// lead builds name for every caller of b. Waiters are released even if the
// build panics (Goravel can panic on an incomplete profile); they then get
// an error, and the next caller builds again.
func (m *Manager) lead(name string, b *connectionBuild) {
	defer func() {
		if recovered := recover(); recovered != nil {
			b.result, b.err = connection{}, fmt.Errorf("tenant connection %q is unavailable: %v", name, recovered)
		}
		m.publish(name, b)
		close(b.done)
	}()
	b.result, b.err = m.build(name)
}

// publish ends b's flight and caches a successful build, unless forget()
// ran for name meanwhile. Errors are never cached.
func (m *Manager) publish(name string, b *connectionBuild) {
	m.connectionMu.Lock()
	defer m.connectionMu.Unlock()
	if m.flights[name] == b {
		delete(m.flights, name)
	}
	if b.err != nil {
		return
	}
	if b.forgotten {
		// forget() ran during the build. The pool is not closed here:
		// Goravel keeps one *sql.DB per name, so a newer build of the same
		// name may already have published this very pool; idle connections
		// are released by ConnMaxIdleTime (PoolLimits).
		b.result, b.err = connection{}, fmt.Errorf("tenant connection %q was removed while it was being opened", name)
		return
	}
	if existing, ok := m.cachedConnection(name); ok {
		// Defensive: only one flight per name publishes at a time. Goravel
		// shares one pool per name, so the "other" build normally holds the
		// same pointer; close ours only if it really is a different pool.
		if b.result.pool != existing.pool {
			_ = b.result.pool.Close()
		}
		b.result = existing
		return
	}
	resolved := b.result
	m.publishConnections(func(next map[string]connection) { next[name] = resolved })
}

// build opens name without holding the manager lock. Only the leader of a
// flight runs it, so tuning happens once per name (PERF-F1), and profiles
// are read only through core/database helpers (PERF-F3).
func (m *Manager) build(name string) (connection, error) {
	if err := m.validateConnection(name); err != nil {
		return connection{}, err
	}
	// Goravel v1.18's named-connection cache is an unguarded map; SafeOrm
	// resolves names under core/database's LockConnections.
	orm := m.database.Connection(name)
	if orm == nil {
		return connection{}, fmt.Errorf("tenant connection %q is unavailable", name)
	}
	query := orm.Query()
	if query == nil {
		return connection{}, fmt.Errorf("tenant connection %q could not initialize its query driver", name)
	}
	cfg := orm.Config()
	// Its cached branch also returns the parent's dbConfig. The selected
	// query owns the actual driver; naming configuration belongs to the
	// named connection, rather than whichever ORM instance was cached first.
	cfg.Driver = query.Driver()
	cfg.Connection = name
	cfg.Prefix = coredatabase.ConnectionString(m.config, name, "prefix")
	cfg.Schema = coredatabase.ConnectionString(m.config, name, "schema")
	if cfg.Driver != "SQLite" && cfg.Driver != "PostgreSQL" {
		return connection{}, fmt.Errorf("tenant driver %q is unsupported", cfg.Driver)
	}
	pool, err := orm.DB()
	if err != nil {
		return connection{}, fmt.Errorf("open tenant connection %s: %w", name, err)
	}
	if pool == nil {
		return connection{}, fmt.Errorf("tenant connection %q has no SQL pool", name)
	}
	// Size tenant pools once, before any caller can use them (PERF-F1). The
	// shared and default connections keep Goravel's database.pool limits.
	if m.pooled(name) {
		if m.tune != nil {
			m.tune(name, pool)
		} else {
			m.tenantPool.apply(pool)
		}
	}
	return connection{pool: pool, config: cfg}, nil
}

// connectionSchema returns the framework schema for name. It holds no
// manager lock: the cached connection is read from the lock-free snapshot,
// and Schema.Connection (which writes the framework's shared named-connection
// cache without going through the request-safe ORM adapter, RACE-01) runs
// under core/database's LockConnections only.
func (m *Manager) connectionSchema(name string) schema.Schema {
	cached, ok := m.cachedConnection(name)
	unlock := coredatabase.LockConnections()
	connected := m.schema.Connection(name)
	unlock()
	if !ok {
		return connected
	}
	cfg := cached.config
	cfg.Connection = name
	return schemaScoped{Schema: connected, config: cfg}
}

// schemaScoped is a named connection's schema for tenancy's own metadata
// reads (inventory, transfer). Scoped migrations never receive it: core's
// runner passes them its own store schema (ADR-23 R61.4, R61.7.3).
//
// HasTable qualifies unqualified names with the connection's PostgreSQL
// schema. Goravel v1.18 lists tables of every schema there, so an idempotent
// tenant migration on one schema (a disposable backup-verification store, or
// the shared store while one exists) would otherwise see another schema's
// table and skip creating its own.
// Metadata reads use the same selected schema explicitly; the framework's
// PostgreSQL grammar accepts schema.table and adds the connection prefix once.
//
// Orm reports this connection's own configuration. Goravel v1.18's cached
// named connection returns the parent's dbConfig (see build), so a migration
// reading Orm().Config().Schema on a verification store would otherwise
// qualify its statements with the shared store's schema and change that
// store instead.
type schemaScoped struct {
	schema.Schema
	config database.Config
}

func (s schemaScoped) HasTable(table string) bool {
	return s.Schema.HasTable(s.qualifiedTable(table))
}

func (s schemaScoped) GetColumns(table string) ([]driver.Column, error) {
	return s.Schema.GetColumns(s.qualifiedTable(table))
}

func (s schemaScoped) GetIndexes(table string) ([]driver.Index, error) {
	return s.Schema.GetIndexes(s.qualifiedTable(table))
}

func (s schemaScoped) qualifiedTable(table string) string {
	if s.config.Driver == "PostgreSQL" && s.config.Schema != "" && !strings.Contains(table, ".") {
		table = s.config.Schema + "." + table
	}
	return table
}

func (s schemaScoped) Orm() orm.Orm { return configuredOrm{Orm: s.Schema.Orm(), config: s.config} }

// configuredOrm is a named connection's ORM with its own configuration.
type configuredOrm struct {
	orm.Orm
	config database.Config
}

func (o configuredOrm) Config() database.Config { return o.config }
func (o configuredOrm) WithContext(ctx context.Context) orm.Orm {
	return configuredOrm{Orm: o.Orm.WithContext(ctx), config: o.config}
}

func (c connection) placeholder(n int) string {
	if c.config.Driver == "PostgreSQL" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
func (c connection) table(name string) string {
	table := quote(c.config.Prefix + name)
	if c.config.Driver == "PostgreSQL" && c.config.Schema != "" {
		table = quote(c.config.Schema) + "." + table
	}
	return table
}
func columnsSQL(columns []string) string {
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = quote(column)
	}
	return strings.Join(out, ",")
}

// Prepare makes a store ready for tenant data before it is used (creation,
// transfer target, restore target, tenant:migrate): it bootstraps the
// store's durable identity, runs core's scoped-migration runner
// (database.MigrateScoped, ADR-23 R48) under the store's migration lock,
// adopts data-only copies of re-added modules (adopt.go; their owners'
// signatures are reapplied through the same runner call, R61.7.3) and
// verifies the
// table inventory. It never changes database.default or the process-global
// Schema.
func (m *Manager) Prepare(ctx context.Context, name string) error {
	if m.scoped == nil {
		return errs.New(errs.Unavailable, "tenancy.storage.migrator_missing", "core.errors.unavailable")
	}
	c, err := m.connection(name)
	if err != nil {
		return err
	}
	// All aliases bootstrap one durable token. Hostnames, DSNs, sockets and
	// connection names cannot reliably establish physical database identity.
	_, bootstrap, err := m.locks.Acquire(ctx, "migration:identity-bootstrap", true)
	if err != nil {
		return err
	}
	identity, err := c.ensureIdentity(ctx)
	bootstrap()
	if err != nil {
		return err
	}
	ctx, release, err := m.locks.Acquire(ctx, "migration:"+identity, true)
	if err != nil {
		return err
	}
	defer release()
	// A re-added module's data-only copies are rebuilt as real tables, and a
	// stopped adoption of a module removed again is undone (adopt.go).
	if err := m.restoreAsides(ctx, c); err != nil {
		return err
	}
	adopting, err := m.prepareAdoption(ctx, c)
	if err != nil {
		return err
	}
	// An adopted module's migrations run again (they are re-runnable) to
	// build its real tables, through core's runner only (ADR-23 R61.7.3).
	adoptingOwners := map[string]bool{}
	for _, table := range adopting {
		adoptingOwners[m.byName[table]] = true
	}
	var reapply []string
	for _, migration := range m.migrations {
		if adoptingOwners[migration.owner] {
			reapply = append(reapply, migration.Signature)
		}
	}
	if err := m.scoped(ctx, coretenancy.Store{Connection: name, Prefix: c.config.Prefix}, reapply...); err != nil {
		return err
	}
	if err := m.finishAdoption(ctx, c, adopting); err != nil {
		return err
	}
	return m.verifyRegistry(ctx, c)
}

// Pending counts registered scoped migrations the store's
// core_scoped_migrations table does not record (one read of core's table).
func (m *Manager) Pending(ctx context.Context, name string) (int, error) {
	c, err := m.connection(name)
	if err != nil {
		return 0, err
	}
	present, err := c.hasTableOn(ctx, c.pool, scopedMigrations)
	if err != nil {
		return 0, err
	}
	if !present {
		return len(m.migrations), nil
	}
	rows, err := c.pool.QueryContext(ctx, "SELECT signature FROM "+c.table(scopedMigrations))
	if err != nil {
		return 0, err
	}
	recorded := map[string]bool{}
	for rows.Next() {
		var signature string
		if err := rows.Scan(&signature); err != nil {
			rows.Close()
			return 0, err
		}
		recorded[signature] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	pending := 0
	for _, migration := range m.migrations {
		if !recorded[migration.Signature] {
			pending++
		}
	}
	return pending, nil
}

// Identity is a durable token for one tenant storage namespace. Call Prepare
// before claiming a new connection. DNS/DSN aliases share the same token; an
// offline database clone retaining its token is conservatively rejected too.
func (m *Manager) Identity(ctx context.Context, name string) (string, error) {
	c, err := m.connection(name)
	if err != nil {
		return "", err
	}
	return c.identityToken(ctx)
}

func (c connection) identityToken(ctx context.Context) (string, error) {
	var token string
	if err := c.pool.QueryRowContext(ctx, "SELECT value FROM "+c.table("tenant_storage_identity")+" WHERE id = 1").Scan(&token); err != nil {
		return "", fmt.Errorf("tenant storage identity is unavailable; migrate the connection first: %w", err)
	}
	if token == "" {
		return "", errors.New("tenant storage identity is empty")
	}
	return token, nil
}

func (c connection) ensureIdentity(ctx context.Context) (string, error) {
	if _, err := c.pool.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+c.table("tenant_storage_identity")+" (id INTEGER PRIMARY KEY CHECK (id = 1), value VARCHAR(64) NOT NULL)"); err != nil {
		return "", err
	}
	if _, err := c.pool.ExecContext(ctx, "INSERT INTO "+c.table("tenant_storage_identity")+" (id,value) VALUES (1,"+c.placeholder(1)+") ON CONFLICT (id) DO NOTHING", rand.Text()); err != nil {
		return "", err
	}
	return c.identityToken(ctx)
}

// verifyRegistry refuses incomplete table inventories and unsafe ownership or keys.
func (m *Manager) verifyRegistry(ctx context.Context, c connection) error {
	var tables []string
	if c.config.Driver == "SQLite" {
		rows, err := c.pool.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			tables = append(tables, name)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	} else {
		rows, err := c.pool.QueryContext(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = "+c.placeholder(1)+" AND table_type = 'BASE TABLE'", schemaName(c))
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			tables = append(tables, name)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	found := map[string]bool{}
	for _, physical := range tables {
		if !strings.HasPrefix(physical, c.config.Prefix) {
			continue
		}
		name := strings.TrimPrefix(physical, c.config.Prefix)
		if reserved[name] || m.landlord[name] {
			continue
		}
		actual, err := c.columnNames(ctx, physical)
		if err != nil {
			return err
		}
		if !slices.Contains(actual, "tenant_id") {
			continue
		}
		_, ok := m.byName[name]
		if !ok {
			if !m.retiredSet[name] {
				if base, aside := strings.CutSuffix(name, retainedAside); aside && (m.retiredSet[base] || m.byName[base] != "") {
					return fmt.Errorf("tenant table %s is the retained copy of %s set aside by an adoption that stopped: run tenant:migrate to finish or undo it", name, base)
				}
				return fmt.Errorf("tenant table %s is missing from the migration registry: no installed module declares it. "+
					"It is usually left by an earlier installation with other modules (use an empty database, or drop the leftover tables), "+
					"or by a module removed without module:remove (reinstall it, then remove it with module:remove)", name)
			}
			// A removed module's table: its columns are whatever the store
			// holds, but it must still be carried safely as tenant data.
			if err := m.verifyRetired(ctx, c, physical, name); err != nil {
				return err
			}
			continue
		}
		found[name] = true
		if _, err := m.activeTable(ctx, c, name); err != nil {
			return err
		}
		if err := m.verifyForeignKeys(ctx, c, physical, false); err != nil {
			return err
		}
	}
	for _, table := range m.tables {
		if !found[table] {
			return fmt.Errorf("tenant table %s is absent or missing tenant_id", table)
		}
	}
	return nil
}
func schemaName(c connection) string {
	if c.config.Schema != "" {
		return c.config.Schema
	}
	return "public"
}

func (c connection) primaryKeys(ctx context.Context, physical string) ([]string, error) {
	return c.primaryKeysOn(ctx, c.pool, physical)
}

// querier is a pool or a transaction: catalogue reads inside a transaction
// see the tables that transaction created.
type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (c connection) primaryKeysOn(ctx context.Context, q querier, physical string) ([]string, error) {
	if c.config.Driver == "SQLite" {
		rows, err := q.QueryContext(ctx, "PRAGMA table_info("+quote(physical)+")")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		keys := map[int]string{}
		for rows.Next() {
			var cid, notnull, pk int
			var name, kind string
			var def any
			if err := rows.Scan(&cid, &name, &kind, &notnull, &def, &pk); err != nil {
				return nil, err
			}
			if pk > 0 {
				keys[pk] = name
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		result := make([]string, len(keys))
		for position, name := range keys {
			result[position-1] = name
		}
		return result, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT a.attname FROM pg_index i
 CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum,position)
 JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
 WHERE i.indrelid = $1::regclass AND i.indisprimary ORDER BY k.position`, quote(schemaName(c))+"."+quote(physical))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, rows.Err()
}
func (c connection) columnNames(ctx context.Context, physical string) ([]string, error) {
	return c.columnNamesOn(ctx, c.pool, physical)
}
func (c connection) columnNamesOn(ctx context.Context, q querier, physical string) ([]string, error) {
	var result []string
	if c.config.Driver == "SQLite" {
		rows, err := q.QueryContext(ctx, "PRAGMA table_info("+quote(physical)+")")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var cid, notnull, pk int
			var name, kind string
			var def any
			if err := rows.Scan(&cid, &name, &kind, &notnull, &def, &pk); err != nil {
				return nil, err
			}
			result = append(result, name)
		}
		return result, rows.Err()
	}
	rows, err := q.QueryContext(ctx, "SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 ORDER BY ordinal_position", schemaName(c), physical)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, rows.Err()
}
