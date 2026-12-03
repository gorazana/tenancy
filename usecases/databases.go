package usecases

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Destination choices accepted from operators: the shared store, a new
// isolated database on the tenant's tier default server, or "new:<server>".
const (
	DestinationShared = "shared"
	DestinationNew    = "new"
	destinationOn     = "new:"
)

// DestinationOn chooses a new isolated database on a specific server.
func DestinationOn(server string) string { return destinationOn + server }

// ErrUnknownDestination means a destination is neither the shared store nor a
// new isolated database (or, when resuming, the tenant's own recorded move).
var ErrUnknownDestination = errors.New("unknown database destination")

// Mover performs a journaled tenant transfer; *Transfer implements it.
type Mover interface {
	Execute(ctx context.Context, tenantID uint, target string) error
}

// TenantReader reads a tenant's current placement.
type TenantReader interface {
	Get(context.Context, uint) (*domain.Tenant, error)
}

// Databases places tenants on the shared store or in isolated databases the
// platform creates on demand. Each isolated database is named by a random
// UUID and serves one tenant; when the tenant moves out it is deleted rather
// than reused, so no tenant's data lingers for another.
type Databases struct {
	registry    contracts.DatabaseRegistry
	provisioner contracts.DatabaseProvisioner
	usage       contracts.DatabaseUsage
	tenants     TenantReader
	mover       Mover
	configured  []string
	shared      string
	servers     []domain.DatabaseServer
	tiers       contracts.TierServers
	health      struct {
		sync.Mutex
		at       time.Time
		problems []DatabaseProblem
	}
	// Warn reports clean-up that could not finish; the move itself succeeded.
	Warn func(format string, args ...any)
}

// NewDatabases takes the statically configured connection profiles, which
// remain valid transfer targets by name but are never created or deleted.
func NewDatabases(registry contracts.DatabaseRegistry, provisioner contracts.DatabaseProvisioner, usage contracts.DatabaseUsage, tenants TenantReader, mover Mover, configured []string, shared string) *Databases {
	return &Databases{registry: registry, provisioner: provisioner, usage: usage, tenants: tenants, mover: mover, configured: slices.Clone(configured), shared: shared, Warn: func(string, ...any) {}}
}

// SetServers configures placement servers (main first) and tier defaults.
func (d *Databases) SetServers(servers []domain.DatabaseServer, tiers contracts.TierServers) {
	d.servers, d.tiers = slices.Clone(servers), tiers
}

// Servers lists the reachable placement servers, the main server first.
func (d *Databases) Servers() []domain.DatabaseServer {
	var available []domain.DatabaseServer
	for _, server := range d.servers {
		if d.provisioner.Available(server) {
			available = append(available, server)
		}
	}
	return available
}

// Server finds an available placement server by key.
func (d *Databases) Server(key string) (domain.DatabaseServer, bool) {
	if key == "" {
		key = domain.MainServer
	}
	for _, server := range d.Servers() {
		if server.Key == key {
			return server, true
		}
	}
	return domain.DatabaseServer{}, false
}

// TierServers maps tier codes to their default server key.
func (d *Databases) TierServers(ctx context.Context) map[string]string {
	if d.tiers == nil {
		return map[string]string{}
	}
	servers, err := d.tiers.TierServers(ctx)
	if err != nil {
		d.Warn("Tier database servers are unavailable: %v", err)
		return map[string]string{}
	}
	return servers
}

// SetTierServer sets a tier's default server for new isolated databases.
func (d *Databases) SetTierServer(ctx context.Context, code, server string) error {
	if d.tiers == nil {
		return nil
	}
	if server != "" && server != domain.MainServer {
		if _, ok := d.Server(server); !ok {
			return ErrUnknownDestination
		}
	}
	return d.tiers.SetTierServer(ctx, code, server)
}

// DefaultServer is where a tenant's new isolated database goes unless an
// operator chooses otherwise: its tier's server, else the main server.
func (d *Databases) DefaultServer(ctx context.Context, tierCode string) domain.DatabaseServer {
	if tierCode != "" {
		if server, ok := d.Server(d.TierServers(ctx)[tierCode]); ok {
			return server
		}
	}
	server, _ := d.Server(domain.MainServer)
	return server
}

// Transfer serves the API and console: "new" creates an isolated database,
// any other value is a connection name handled by Resume.
func (d *Databases) Transfer(ctx context.Context, tenantID uint, target string) (string, error) {
	if target == DestinationNew || strings.HasPrefix(target, destinationOn) {
		return d.Move(ctx, tenantID, target)
	}
	return target, d.Resume(ctx, tenantID, target)
}

// Connect registers the profile for one recorded connection name, reporting
// whether it is a recorded tenant database.
func (d *Databases) Connect(ctx context.Context, connection string) bool {
	ok, err := d.Lookup(ctx, connection)
	return ok && err == nil
}

// Lookup registers the profile for one recorded connection name. It answers
// (false, nil) when the name is not a recorded tenant database (a name
// without the tdb_ prefix runs no query) and an error when the registry
// could not be read or the profile could not be registered, so the storage
// manager can tell "unknown" (cached briefly) from "unavailable" (never
// cached, PERF-F15d).
func (d *Databases) Lookup(ctx context.Context, connection string) (bool, error) {
	if !strings.HasPrefix(connection, "tdb_") {
		return false, nil
	}
	database, err := d.registry.DatabaseByConnection(ctx, connection)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := d.provisioner.Register(database); err != nil {
		return false, err
	}
	return true, nil
}

// ByConnection finds the recorded database behind a connection name.
func (d *Databases) ByConnection(ctx context.Context, connection string) (domain.Database, bool) {
	if !strings.HasPrefix(connection, "tdb_") {
		return domain.Database{}, false
	}
	database, err := d.registry.DatabaseByConnection(ctx, connection)
	if err != nil {
		return domain.Database{}, false
	}
	return database, true
}

// ValidDestination reports whether Move accepts the choice, without doing
// anything: "shared", "new" or "new:<configured server>".
func (d *Databases) ValidDestination(choice string) bool {
	if choice == DestinationShared || choice == DestinationNew {
		return true
	}
	key, chosen := strings.CutPrefix(choice, destinationOn)
	if !chosen {
		return false
	}
	_, ok := d.Server(key)
	return ok
}

// Placement returns the tenant's current and pending connections.
func (d *Databases) Placement(ctx context.Context, tenantID uint) (current, pending string, err error) {
	tenant, err := d.tenants.Get(ctx, tenantID)
	if err != nil {
		return "", "", err
	}
	return tenant.Connection, tenant.PendingConnection, nil
}

// MoveOnce is Move for background work that may run more than once: a
// recorded move is resumed, and a tenant that has already left `from` is
// not moved again.
func (d *Databases) MoveOnce(ctx context.Context, tenantID uint, choice, from string) (string, error) {
	tenant, err := d.tenants.Get(ctx, tenantID)
	if err != nil {
		return "", err
	}
	if tenant.CleanupConnection != "" {
		return tenant.Connection, d.Resume(ctx, tenantID, tenant.Connection)
	}
	if tenant.PendingConnection != "" {
		return tenant.PendingConnection, d.Resume(ctx, tenantID, tenant.PendingConnection)
	}
	if tenant.Connection != from {
		return tenant.Connection, nil
	}
	return d.Move(ctx, tenantID, choice)
}

// ResumeOnce resumes a move to target unless the tenant is already there.
func (d *Databases) ResumeOnce(ctx context.Context, tenantID uint, target string) error {
	tenant, err := d.tenants.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	if tenant.Connection == target && tenant.PendingConnection == "" && tenant.CleanupConnection == "" {
		return nil
	}
	return d.Resume(ctx, tenantID, target)
}

// Move places a tenant on the shared store ("shared") or in a newly created
// isolated database ("new") and returns the connection it now uses.
func (d *Databases) Move(ctx context.Context, tenantID uint, choice string) (string, error) {
	tenant, err := d.tenants.Get(ctx, tenantID)
	if err != nil {
		return "", err
	}
	var target string
	switch {
	case choice == DestinationShared:
		target = d.shared
	case choice == DestinationNew || strings.HasPrefix(choice, destinationOn):
		server := d.DefaultServer(ctx, tenant.TierCode)
		if key, chosen := strings.CutPrefix(choice, destinationOn); chosen {
			var ok bool
			if server, ok = d.Server(key); !ok {
				return "", ErrUnknownDestination
			}
		}
		database, err := d.provisioner.Create(ctx, uuid.NewString(), server)
		if err != nil {
			return "", fmt.Errorf("create isolated database: %w", err)
		}
		if err := d.registry.AddDatabase(ctx, database); err != nil {
			d.drop(ctx, database)
			return "", err
		}
		target = database.Connection
	default:
		return "", ErrUnknownDestination
	}
	return target, d.run(ctx, tenant, target)
}

// Resume finishes a tenant's recorded move, or transfers by connection name
// (API): the shared store, a configured profile, or the tenant's own recorded
// destination. Another tenant's database is never a destination.
func (d *Databases) Resume(ctx context.Context, tenantID uint, target string) error {
	tenant, err := d.tenants.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	own := target != "" && (target == tenant.PendingConnection || target == tenant.Connection)
	if target != d.shared && !slices.Contains(d.configured, target) && !own {
		return ErrUnknownDestination
	}
	return d.run(ctx, tenant, target)
}

// run transfers the tenant, then deletes the platform database it left. A new
// database whose move never started is deleted too.
func (d *Databases) run(ctx context.Context, tenant *domain.Tenant, target string) error {
	left := tenant.Connection
	if tenant.CleanupConnection != "" {
		left = tenant.CleanupConnection
	}
	if err := d.mover.Execute(ctx, tenant.ID, target); err != nil {
		d.release(ctx, target)
		return err
	}
	if left != target {
		d.release(ctx, left)
	}
	return nil
}

// release deletes a platform-created database that no tenant holds.
func (d *Databases) release(ctx context.Context, connection string) {
	database, ok := d.ByConnection(ctx, connection)
	if !ok {
		return
	}
	owners, err := d.usage.DatabaseOwners(ctx)
	if err != nil {
		d.Warn("Tenant database %s was kept: %v", database.ID, err)
		return
	}
	if _, held := owners[connection]; held {
		return
	}
	d.drop(ctx, database)
}

func (d *Databases) drop(ctx context.Context, database domain.Database) {
	if err := d.provisioner.Drop(ctx, database); err != nil {
		d.Warn("Tenant database %s could not be deleted: %v", database.ID, err)
		return
	}
	if err := d.registry.RemoveDatabase(ctx, database.ID); err != nil {
		d.Warn("Tenant database %s was deleted but is still recorded: %v", database.ID, err)
	}
}

// DatabaseProblem is a recorded isolated database that cannot be trusted:
// its server was removed or repointed, it cannot be reached, or it was left
// behind after its tenant moved out.
type DatabaseProblem struct {
	Database domain.Database
	Tenant   uint   // 0 when no tenant holds it
	Severity string // "danger" (a tenant cannot open) or "warning"
	Message  string
}

// healthTTL bounds how often pages re-probe every isolated database.
const healthTTL = 2 * time.Minute

// Health checks every recorded isolated database, caching results briefly
// unless fresh is set. A held database must be reachable on its configured
// server and carry the identity token its tenant claimed; anything else means
// a server was removed or repointed, and the tenant cannot open.
func (d *Databases) Health(ctx context.Context, fresh bool) ([]DatabaseProblem, error) {
	d.health.Lock()
	defer d.health.Unlock()
	if !fresh && !d.health.at.IsZero() && time.Since(d.health.at) < healthTTL {
		return slices.Clone(d.health.problems), nil
	}
	recorded, err := d.registry.Databases(ctx)
	if err != nil {
		return nil, err
	}
	owners, err := d.usage.DatabaseOwners(ctx)
	if err != nil {
		return nil, err
	}
	var problems []DatabaseProblem
	for _, database := range recorded {
		tenant, held := owners[database.Connection]
		server := database.Server
		if server == "" {
			server = domain.MainServer
		}
		identity, err := d.provisioner.Probe(ctx, database)
		switch {
		case err != nil && held:
			message := "Cannot reach this workspace’s database on the “" + server + "” server: " + shortError(err)
			if errors.Is(err, domain.ErrServerMissing) {
				message = "The “" + server + "” server is no longer configured, so this workspace cannot open. Restore its TENANT_SERVER settings exactly as they were."
			}
			problems = append(problems, DatabaseProblem{Database: database, Tenant: tenant, Severity: "danger", Message: message})
		case held:
			if owner, err := d.usage.IdentityOwner(ctx, identity); err != nil || owner != tenant {
				problems = append(problems, DatabaseProblem{Database: database, Tenant: tenant, Severity: "danger", Message: "The “" + server + "” server now points at a different database than the one this workspace was moved into. Restore the server’s original connection settings; never repoint a server that holds workspace data."})
			}
		default:
			problems = append(problems, DatabaseProblem{Database: database, Severity: "warning", Message: "No workspace uses this database and it was not deleted. Remove it with artisan tenant:databases --prune."})
		}
	}
	d.health.at, d.health.problems = time.Now(), problems
	return slices.Clone(problems), nil
}

// Prune deletes recorded databases that no tenant holds and reports how many.
func (d *Databases) Prune(ctx context.Context) (int, error) {
	recorded, err := d.registry.Databases(ctx)
	if err != nil {
		return 0, err
	}
	for _, database := range recorded {
		d.release(ctx, database.Connection)
	}
	remaining, err := d.registry.Databases(ctx)
	if err != nil {
		return 0, err
	}
	d.health.Lock()
	d.health.at = time.Time{}
	d.health.Unlock()
	return len(recorded) - len(remaining), nil
}

func shortError(err error) string {
	message := err.Error()
	if len(message) > 160 {
		message = message[:160] + "…"
	}
	return message
}
