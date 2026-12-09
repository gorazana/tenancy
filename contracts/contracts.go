package contracts

import (
	"context"
	"github.com/gorazana/tenancy/domain"
	"time"
)

type TenantInput struct {
	Name, Slug string
	// Host is the new tenant's first, primary web address. Creation always
	// requires it for an ordinary tenant and refuses it for the platform
	// site; storage saves it with the tenant in one transaction (ADR-23
	// R62.3). Updates never read it.
	Host string
	// OperatorID is the installation account given membership of the new
	// tenant (SEC-012); 0 only for System work (ADR-23 R59.8.2).
	OperatorID                     uint
	TierCode, LicenseStatus        string
	LicenseStartsAt, LicenseEndsAt *time.Time
	// LicenseDuration recalculates the end from the start when supplied.
	LicenseDuration *domain.LicenceDuration
	// Purpose is set only at creation (domain.PurposePlatformSite for the
	// reserved platform-site tenant); updates never change it.
	Purpose string
	// OwnerName and OwnerEmail name the tenant owner to invite at creation
	// through security.accounts (ADR-23 R43, R62.3): both or neither.
	// Storage ignores them; updates never read them.
	OwnerName, OwnerEmail string
}
type TenantQuery struct {
	Search, Status, TierCode string
	Page, PerPage            int
	// Ordinary leaves out reserved tenants (a non-empty purpose), such as
	// the platform site, from lists and totals.
	Ordinary bool
}
type TenantPage struct {
	Tenants       []domain.Tenant
	Total         int
	Page, PerPage int
}
type TenantDetails struct {
	Restoring bool
	Tenant    domain.Tenant
	Domains   []domain.Domain
	Operators []domain.Operator
	Tier      *domain.Tier
}
type TierInput struct {
	Code, Name, Description string
	Active                  bool
	// Server changes placement atomically with the tier when supplied.
	Server *string
}

// AdministrationRepository is the landlord administration consumer's metadata port.
type AdministrationRepository interface {
	CreateTenant(context.Context, TenantInput, string) (*domain.Tenant, error)
	SearchTenants(context.Context, TenantQuery) (TenantPage, error)
	TenantDetails(context.Context, uint) (TenantDetails, error)
	UpdateTenant(context.Context, uint, TenantInput) error
	ArchiveTenant(context.Context, uint, bool) error
	Tiers(context.Context) ([]domain.Tier, error)
	SaveTier(context.Context, TierInput) error
	DeleteTier(context.Context, string) error
	RemoveDomain(context.Context, uint, string) error
}

// TenantBatch reads several tenants, and their domains, in a fixed number
// of statements for landlord lists (PERF-F7). Optional on an
// AdministrationRepository: without it Administration reads one at a time.
type TenantBatch interface {
	TenantsByID(context.Context, ...uint) ([]domain.Tenant, error)
	Domains(context.Context, ...uint) (map[uint][]domain.Domain, error)
}

// PurposeTenants finds the reserved tenant of a purpose (CMS-PLAT-01).
type PurposeTenants interface {
	// TenantWithPurpose returns domain.ErrNotFound when none exists.
	TenantWithPurpose(ctx context.Context, purpose string) (*domain.Tenant, error)
}

// ProfileRepository stores each tenant's optional profile and logo reference.
type ProfileRepository interface {
	Profile(context.Context, uint) (domain.Profile, error)
	SaveProfile(context.Context, uint, domain.Profile) error
	SetLogo(context.Context, uint, string) error
}

// LogoFiles stores logo images outside the database.
type LogoFiles interface {
	Save(tenantID uint, data []byte, extension string) (string, error)
	Read(path string) ([]byte, error)
	Remove(path string) error
}

// DatabaseUsage reports which tenant holds each tenant connection.
type DatabaseUsage interface {
	DatabaseOwners(context.Context) (map[string]uint, error)
	// IdentityOwner is the tenant that claimed a storage identity token (0 if none).
	IdentityOwner(ctx context.Context, identity string) (uint, error)
}

// DatabaseRegistry records the isolated databases the platform created.
type DatabaseRegistry interface {
	Databases(context.Context) ([]domain.Database, error)
	// DatabaseByConnection returns domain.ErrNotFound when nothing is recorded.
	DatabaseByConnection(ctx context.Context, connection string) (domain.Database, error)
	AddDatabase(context.Context, domain.Database) error
	RemoveDatabase(ctx context.Context, id string) error
}

// DatabaseProvisioner creates empty isolated databases on the shared engine
// and makes recorded databases' connection profiles available.
type DatabaseProvisioner interface {
	// Create makes an empty database for id on the given server.
	Create(ctx context.Context, id string, server domain.DatabaseServer) (domain.Database, error)
	// Available reports whether a server is reachable and uses the shared engine.
	Available(domain.DatabaseServer) bool
	Register(domain.Database) error
	// Drop deletes a database that holds no tenant rows.
	Drop(context.Context, domain.Database) error
	// Probe reaches a database read-only and returns its identity token.
	Probe(context.Context, domain.Database) (string, error)
}

// TierServers stores each tier's default server for new isolated databases.
type TierServers interface {
	TierServers(context.Context) (map[string]string, error)
	SetTierServer(ctx context.Context, code, server string) error
}

const (
	RepositoryBinding = "tenancy.repository"
	StorageBinding    = "tenancy.storage"
	LocksBinding      = "tenancy.locks"
)

type Repository interface {
	Create(context.Context, string, string, string, uint) (*domain.Tenant, error)
	Get(context.Context, uint) (*domain.Tenant, error)
	FindByHost(context.Context, string) (*domain.Tenant, error)
	ListForUser(context.Context, uint) ([]domain.Tenant, error)
	List(context.Context) ([]domain.Tenant, error)
	IsMember(context.Context, uint, uint) (bool, error)
	AddMember(context.Context, uint, uint) error
	// AddDomain makes the tenant's first domain primary.
	AddDomain(context.Context, uint, string) error
	// Domains lists the given tenants' domains, ordered by host.
	Domains(context.Context, ...uint) (map[uint][]domain.Domain, error)
	// SetPrimaryDomain atomically makes one owned host the tenant's only primary.
	SetPrimaryDomain(context.Context, uint, string) error
	SetStatus(context.Context, uint, string) error
	// Connection claims use Storage.Identity tokens, never profile names or DSNs.
	ReserveConnection(context.Context, uint, string) error
	ReleaseConnection(context.Context, uint, string) error
	// StartMove atomically claims a nonempty physical identity and journals its
	// destination; shared destinations pass an empty identity.
	StartMove(context.Context, uint, uint64, string, string) error
	Cutover(context.Context, uint, uint64, string) error
	// ClearCleanup atomically retires the physical claim and retry marker.
	ClearCleanup(context.Context, uint, string, string) error
}

type Storage interface {
	SharedConnection() string
	// Identity reads the persistent storage token initialized by Prepare.
	Identity(context.Context, string) (string, error)
	// Prepare makes a store ready before it is used: its identity, core's
	// scoped migrations (database.MigrateScoped) and the table inventory.
	Prepare(context.Context, string) error
	ValidateTransfer(context.Context, string, string) error
	Empty(context.Context, string, uint) (bool, error)
	// Copy returns success only after validating that all registered tenant data
	// reached the destination; it must not delete source data.
	Copy(context.Context, uint, string, string, bool) error
	Cleanup(context.Context, string, uint) error
}

// The release function holds a request's shared lock through its last tenant
// query. Implementations must coordinate every process that serves the tenant.
//
// Acquire returns a context derived from its argument that carries the lock's
// ownership. Work done while holding the lock, including nested Acquire calls,
// must use that context: a bounded implementation admits nested locks of the
// same owner without waiting for capacity, so they cannot deadlock behind
// other outermost holders (PERF-004). A nested acquisition made with a context
// that lacks the ownership is treated as a new outermost holder.
type Locks interface {
	Acquire(context.Context, string, bool) (context.Context, func(), error)
}

// RestoreMetadata manages only operation-owned new tenant metadata. It never
// changes existing tables or repurposes a normal tenant as a restore target.
type RestoreMetadata interface {
	RestoreTenant(context.Context, string, uint, bool) (*domain.Tenant, error)
	DeleteRestoreTenant(context.Context, uint, string) error
}
