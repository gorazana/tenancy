package repositories

import (
	"context"
	"errors"
	"fmt"
	"strings"

	contractsdb "github.com/goravel/framework/contracts/database/db"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/database/db"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/database/mappers"
	"github.com/gorazana/tenancy/domain"
)

// Tenants stores landlord tenancy metadata through Goravel's ORM with
// entities and mappers. INSERT … ON CONFLICT statements stay native (Exec)
// because the builder cannot express them.
type Tenants struct {
	query    func(context.Context) orm.Query
	shared   string
	accounts func() security.Accounts
}

var (
	_ contracts.Repository     = (*Tenants)(nil)
	_ contracts.PurposeTenants = (*Tenants)(nil)
)

// NewTenants uses the landlord (default) ORM connection. No request ever
// changes Goravel's process-wide default connection, including requests on
// isolated tenant DBs. Operators are installation accounts of
// security.accounts; nil accounts means the capability is not bound.
func NewTenants(database orm.Orm, sharedConnection string, accounts security.Accounts) (*Tenants, error) {
	return NewTenantsResolving(database, sharedConnection, func() security.Accounts { return accounts })
}

// NewTenantsResolving is NewTenants with security.accounts resolved at call
// time (ADR-23 R59.8.1): accounts returns nil while the capability is not
// bound, and the repository then knows only the actor in scope.
func NewTenantsResolving(database orm.Orm, sharedConnection string, accounts func() security.Accounts) (*Tenants, error) {
	if database == nil || sharedConnection == "" || accounts == nil {
		return nil, domain.ErrInvalid
	}
	config := database.Config()
	if config.Driver != "SQLite" && config.Driver != "PostgreSQL" {
		return nil, errors.New("unsupported landlord database driver")
	}
	return &Tenants{query: func(ctx context.Context) orm.Query { return database.WithContext(ctx).Query() }, shared: sharedConnection, accounts: accounts}, nil
}

// ErrAccountsUnbound is returned when an operation names an installation
// account other than the actor in scope while security.accounts is not bound
// (ADR-23 R59.8.1). Nothing is written.
func ErrAccountsUnbound() error {
	return errs.New(errs.Unsupported, "tenancy.accounts.unbound", "tenancy.accounts.unbound")
}

// account reads only the provider's credential-free installation account. A
// provider failure or a malformed answer never grants membership access.
// Without security.accounts only the User actor in scope is known: it is the
// authenticated actor, so it is its own active account; any other id is
// ErrAccountsUnbound.
func (r *Tenants) account(ctx context.Context, id uint) (security.Account, bool, error) {
	if id == 0 {
		return security.Account{}, false, nil
	}
	if r.accounts() == nil {
		actor := kernelscope.From(ctx).Actor
		if self, ok := actor.Account(); ok && actor.Kind == kernelscope.User && uint64(self) == uint64(id) {
			return security.Account{ID: self, Active: true}, true, nil
		}
		return security.Account{}, false, ErrAccountsUnbound()
	}
	accounts, _, err := r.operators(ctx, []uint{id})
	if err != nil {
		return security.Account{}, false, err
	}
	account, exists := accounts[id]
	return account, exists, nil
}

// operators finds installation accounts by id in installation scope, whatever
// tenant ctx is in (operators are never tenant accounts). Unknown ids and
// answers under another id are omitted. bound is false, with no lookup, when
// security.accounts is not bound.
func (r *Tenants) operators(ctx context.Context, ids []uint) (map[uint]security.Account, bool, error) {
	accounts := r.accounts()
	if accounts == nil {
		return map[uint]security.Account{}, false, nil
	}
	wanted := make([]kernelscope.ActorID, 0, len(ids))
	for _, id := range ids {
		wanted = append(wanted, kernelscope.ActorID(id))
	}
	found, err := accounts.Find(kernelscope.WithTenant(ctx, 0), wanted...)
	if err != nil {
		return nil, true, err
	}
	result := make(map[uint]security.Account, len(found))
	for _, id := range ids {
		if account, ok := found[kernelscope.ActorID(id)]; ok && account.ID == kernelscope.ActorID(id) {
			result[id] = account
		}
	}
	return result, true, nil
}

// transaction runs fn in one landlord transaction.
func (r *Tenants) transaction(ctx context.Context, fn func(tx orm.Query) error) error {
	tx, err := r.query(ctx).BeginTransaction()
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func conflict(err error) error {
	if err == nil {
		return nil
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "unique constraint") || strings.Contains(text, "duplicate key") || strings.Contains(text, "primary key") {
		return fmt.Errorf("%w: duplicate tenant metadata", domain.ErrConflict)
	}
	if strings.Contains(text, "foreign key") {
		return fmt.Errorf("%w: missing tenant or user", domain.ErrNotFound)
	}
	return err
}

func (r *Tenants) Create(ctx context.Context, name, slug, connection string, ownerID uint) (*domain.Tenant, error) {
	return r.CreateTenant(ctx, contracts.TenantInput{Name: name, Slug: slug, OperatorID: ownerID, LicenseStatus: domain.LicenseActive}, connection)
}
func (r *Tenants) CreateTenant(ctx context.Context, in contracts.TenantInput, connection string) (*domain.Tenant, error) {
	name, slug, ownerID := in.Name, in.Slug, in.OperatorID
	if in.LicenseStatus == "" {
		in.LicenseStatus = domain.LicenseActive
	}
	name = strings.TrimSpace(name)
	normalized, err := domain.NormalizeSlug(slug)
	// Only System work creates a tenant without an operator (ADR-23 R59.8.2).
	if err != nil || name == "" || len(name) > 200 || (ownerID == 0 && kernelscope.From(ctx).Actor.Kind != kernelscope.System) {
		return nil, domain.ErrInvalid
	}
	host := ""
	if in.Host != "" {
		if host, err = domain.NormalizeHost(in.Host); err != nil {
			return nil, domain.ErrInvalid
		}
	}
	if connection == "" {
		connection = r.shared
	}
	// New tenants start shared; Transfer verifies physical identity and owns
	// exclusive database claims before provisioning isolated storage.
	if len(connection) > 100 || connection != r.shared {
		return nil, domain.ErrInvalid
	}
	if ownerID != 0 {
		if _, exists, err := r.account(ctx, ownerID); err != nil {
			return nil, err
		} else if !exists {
			return nil, domain.ErrNotFound
		}
	}
	var tenant *domain.Tenant
	err = r.transaction(ctx, func(tx orm.Query) error {
		var tierActive bool
		if in.TierCode != "" {
			var tiers []entities.Tier
			if err := tx.Model(&entities.Tier{}).Where("code = ?", in.TierCode).Limit(1).Get(&tiers); err != nil {
				return err
			}
			if len(tiers) == 0 {
				return domain.ErrInvalid
			}
			tierActive = tiers[0].Active
		}
		record := &entities.Tenant{Name: name, Slug: normalized, Status: domain.StatusActive, Connection: connection, Version: 1, TierCode: in.TierCode, LicenseStatus: in.LicenseStatus, LicenseStartsAt: in.LicenseStartsAt, LicenseEndsAt: in.LicenseEndsAt, Purpose: in.Purpose}
		if err := tx.Create(record); err != nil {
			return conflict(err)
		}
		if host != "" {
			// The first domain is saved with the tenant (ADR-23 R62.3): a
			// host bound meanwhile rolls the tenant back.
			result, err := tx.Exec("INSERT INTO tenant_domains (host,tenant_id,is_primary) VALUES (?,?,?) ON CONFLICT (host) DO NOTHING", host, record.ID, true)
			if err != nil {
				return conflict(err)
			}
			if result.RowsAffected == 0 {
				return domain.ErrHostTaken
			}
		}
		if ownerID != 0 {
			if err := tx.Create(&entities.Membership{TenantID: record.ID, UserID: ownerID}); err != nil {
				return conflict(err)
			}
		}
		record.TierActive = tierActive
		tenant = mappers.TenantToDomain(record)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tenant, nil
}
func (r *Tenants) Get(ctx context.Context, id uint) (*domain.Tenant, error) {
	return r.findWithTier(r.query(ctx).Where("tenants.id = ?", id))
}

// TenantWithPurpose reads the reserved tenant of a purpose (at most one
// exists: a partial unique index enforces it).
func (r *Tenants) TenantWithPurpose(ctx context.Context, purpose string) (*domain.Tenant, error) {
	if purpose == "" {
		return nil, domain.ErrInvalid
	}
	return r.findWithTier(r.query(ctx).Where("tenants.purpose = ?", purpose))
}
func (r *Tenants) FindByHost(ctx context.Context, host string) (*domain.Tenant, error) {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	// host is the domain table's primary key, so the join yields one row.
	return r.findWithTier(r.query(ctx).Join("INNER JOIN tenant_domains ON tenant_domains.tenant_id = tenants.id").Where("tenant_domains.host = ?", host))
}

// findWithTier reads one tenant and its tier state in a single query. A tier
// code with no tier row reads as inactive, as the separate lookup did.
func (r *Tenants) findWithTier(query orm.Query) (*domain.Tenant, error) {
	var rows []entities.TenantWithTier
	if err := query.Model(&entities.Tenant{}).
		SelectRaw("tenants.*, COALESCE(tier.active, FALSE) AS tier_enabled").
		Join("LEFT JOIN tenant_tiers AS tier ON tier.code = tenants.tier_code").
		Limit(1).Scan(&rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, domain.ErrNotFound
	}
	t := mappers.TenantToDomain(&rows[0].Tenant)
	t.TierActive = t.TierCode != "" && rows[0].TierEnabled
	return t, nil
}

// list reads tenants and hydrates their tier state.
func (r *Tenants) list(ctx context.Context, query orm.Query) ([]domain.Tenant, error) {
	var rows []entities.Tenant
	if err := query.Get(&rows); err != nil {
		return nil, err
	}
	result := make([]domain.Tenant, 0, len(rows))
	for i := range rows {
		result = append(result, *mappers.TenantToDomain(&rows[i]))
	}
	if err := r.hydrateTierStates(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

// Batch tier state hydration keeps every returned Tenant suitable for access checks,
// including list projections.
func (r *Tenants) hydrateTierStates(ctx context.Context, tenants []domain.Tenant) error {
	codes := []any{}
	seen := map[string]bool{}
	for _, tenant := range tenants {
		if tenant.TierCode != "" && !seen[tenant.TierCode] {
			seen[tenant.TierCode] = true
			codes = append(codes, tenant.TierCode)
		}
	}
	states := map[string]bool{}
	for start := 0; start < len(codes); start += 100 {
		end := min(start+100, len(codes))
		var tiers []entities.Tier
		if err := r.query(ctx).Model(&entities.Tier{}).Select("code", "active").WhereIn("code", codes[start:end]).Get(&tiers); err != nil {
			return err
		}
		for _, tier := range tiers {
			states[tier.Code] = tier.Active
		}
	}
	for i := range tenants {
		tenants[i].TierActive = states[tenants[i].TierCode]
	}
	return nil
}

// TenantsByID reads the given tenants with their tier state, 500 IDs per
// statement, ordered by ID; unknown IDs are left out (PERF-F7).
func (r *Tenants) TenantsByID(ctx context.Context, ids ...uint) ([]domain.Tenant, error) {
	out := []domain.Tenant{}
	for start := 0; start < len(ids); start += 500 {
		chunk := []any{}
		for _, id := range ids[start:min(start+500, len(ids))] {
			chunk = append(chunk, id)
		}
		rows, err := r.list(ctx, r.query(ctx).Model(&entities.Tenant{}).WhereIn("id", chunk).Order("id"))
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}
func (r *Tenants) List(ctx context.Context) ([]domain.Tenant, error) {
	return r.list(ctx, r.query(ctx).Model(&entities.Tenant{}).Order("id"))
}

// IDsAfter is the keyset page used by bounded tenant sweeps (PERF-015): at
// most limit IDs of tenants that are not archived, greater than after, in
// ascending order. It reads only the primary key.
func (r *Tenants) IDsAfter(ctx context.Context, after uint, limit int) ([]uint, error) {
	ids := []uint{}
	if limit <= 0 {
		return ids, nil
	}
	err := r.query(ctx).Model(&entities.Tenant{}).Where("id > ?", after).Where("status <> ?", domain.StatusArchived).
		Order("id").Limit(limit).Pluck("id", &ids)
	return ids, err
}

// AllIDsAfter is IDsAfter with archived tenants included: the store walk of
// tenancy.Stores.After (ADR-23 R61.5).
func (r *Tenants) AllIDsAfter(ctx context.Context, after uint, limit int) ([]uint, error) {
	ids := []uint{}
	if limit <= 0 {
		return ids, nil
	}
	err := r.query(ctx).Model(&entities.Tenant{}).Where("id > ?", after).Order("id").Limit(limit).Pluck("id", &ids)
	return ids, err
}

func (r *Tenants) ListForUser(ctx context.Context, userID uint) ([]domain.Tenant, error) {
	account, exists, err := r.account(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !exists || !account.Active {
		return []domain.Tenant{}, nil
	}
	// (tenant_id, user_id) is the access key, so the join yields one row per tenant.
	return r.list(ctx, r.query(ctx).Model(&entities.Tenant{}).Select("tenants.*").
		Join("INNER JOIN tenant_landlord_access ON tenant_landlord_access.tenant_id = tenants.id").
		Where("tenant_landlord_access.user_id = ?", userID).Order("tenants.id"))
}
func (r *Tenants) IsMember(ctx context.Context, tenantID, userID uint) (bool, error) {
	account, exists, err := r.account(ctx, userID)
	if err != nil || !exists || !account.Active {
		return false, err
	}
	return r.query(ctx).Model(&entities.Membership{}).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).Exists()
}
func (r *Tenants) AddMember(ctx context.Context, tenantID, userID uint) error {
	if userID == 0 || tenantID == 0 {
		return domain.ErrInvalid
	}
	if _, exists, err := r.account(ctx, userID); err != nil {
		return err
	} else if !exists {
		return domain.ErrNotFound
	}
	// Account existence is owned by its provider. INSERT SELECT also validates
	// the tenant when SQLite foreign keys are disabled and stays idempotent.
	result, err := r.query(ctx).Exec("INSERT INTO tenant_landlord_access (tenant_id,user_id) SELECT ?,? WHERE EXISTS (SELECT 1 FROM tenants WHERE id = ?) ON CONFLICT (tenant_id,user_id) DO NOTHING", tenantID, userID, tenantID)
	if err != nil {
		return conflict(err)
	}
	if result.RowsAffected == 0 {
		// Membership rows exist regardless of status; IsMember reports effect.
		exists, err := r.query(ctx).Model(&entities.Membership{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Exists()
		if err != nil {
			return err
		}
		if !exists {
			return domain.ErrNotFound
		}
	}
	return nil
}
func (r *Tenants) AddDomain(ctx context.Context, tenantID uint, host string) error {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return err
	}
	// The first domain of a tenant becomes its primary; the partial unique
	// index refuses a second primary if two first domains ever raced.
	result, err := r.query(ctx).Exec("INSERT INTO tenant_domains (host,tenant_id,is_primary) SELECT ?,?,NOT EXISTS (SELECT 1 FROM tenant_domains WHERE tenant_id = ? AND is_primary) WHERE EXISTS (SELECT 1 FROM tenants WHERE id = ?) ON CONFLICT (host) DO NOTHING", host, tenantID, tenantID, tenantID)
	if err != nil {
		return conflict(err)
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var domains []entities.Domain
	if err = r.query(ctx).Model(&entities.Domain{}).Where("host = ?", host).Limit(1).Get(&domains); err != nil {
		return err
	}
	if len(domains) == 0 {
		return domain.ErrNotFound
	}
	if domains[0].TenantID != tenantID {
		return domain.ErrConflict
	}
	return nil
}

// Domains reads the given tenants' domains, ordered by host.
func (r *Tenants) Domains(ctx context.Context, tenantIDs ...uint) (map[uint][]domain.Domain, error) {
	result := map[uint][]domain.Domain{}
	for start := 0; start < len(tenantIDs); start += 500 {
		ids := []any{}
		for _, id := range tenantIDs[start:min(start+500, len(tenantIDs))] {
			ids = append(ids, id)
		}
		var rows []entities.Domain
		if err := r.query(ctx).Model(&entities.Domain{}).WhereIn("tenant_id", ids).Order("host").Get(&rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			result[row.TenantID] = append(result[row.TenantID], mappers.DomainToDomain(row))
		}
	}
	return result, nil
}

// SetPrimaryDomain clears the previous primary before flagging the new one,
// in one transaction, so the one-primary index never sees two.
func (r *Tenants) SetPrimaryDomain(ctx context.Context, tenantID uint, host string) error {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return err
	}
	return r.transaction(ctx, func(tx orm.Query) error {
		if _, err := tx.Model(&entities.Domain{}).Where("tenant_id = ? AND host <> ? AND is_primary", tenantID, host).Update("is_primary", false); err != nil {
			return conflict(err)
		}
		result, err := tx.Model(&entities.Domain{}).Where("tenant_id = ? AND host = ?", tenantID, host).Update("is_primary", true)
		if err == nil && result.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		return affected(result, err)
	})
}

// affected requires a write to change exactly one row (a compare-and-swap).
func affected(result *contractsdb.Result, err error) error {
	if err != nil {
		return conflict(err)
	}
	if result.RowsAffected != 1 {
		return domain.ErrConflict
	}
	return nil
}

// idle limits tenant metadata writes to tenants with no transfer journal.
const idle = "pending_connection = '' AND cleanup_connection = ''"

func (r *Tenants) SetStatus(ctx context.Context, id uint, status string) error {
	if status != domain.StatusActive && status != domain.StatusSuspended {
		return domain.ErrInvalid
	}
	return affected(r.query(ctx).Model(&entities.Tenant{}).
		Where("id = ? AND status <> ? AND archived_at IS NULL AND "+idle, id, domain.StatusMoving).
		Update(map[string]any{"status": status, "version": db.Raw("version + 1")}))
}

// claimOwner returns the tenant holding a physical database claim, or 0.
func claimOwner(query orm.Query, identity string) (uint, error) {
	var claims []entities.DatabaseClaim
	if err := query.Model(&entities.DatabaseClaim{}).Where("connection = ?", identity).Limit(1).Get(&claims); err != nil {
		return 0, err
	}
	if len(claims) == 0 {
		return 0, nil
	}
	return claims[0].TenantID, nil
}

func (r *Tenants) ReserveConnection(ctx context.Context, tenantID uint, connection string) error {
	if connection == r.shared {
		return nil
	}
	if connection == "" || len(connection) > 100 {
		return domain.ErrInvalid
	}
	_, err := r.query(ctx).Exec("INSERT INTO tenant_database_claims (connection,tenant_id) SELECT ?,? WHERE EXISTS (SELECT 1 FROM tenants WHERE id = ?) ON CONFLICT (connection) DO NOTHING", connection, tenantID, tenantID)
	if err != nil {
		return conflict(err)
	}
	owner, err := claimOwner(r.query(ctx), connection)
	if err != nil {
		return err
	}
	if owner == 0 {
		return domain.ErrNotFound
	}
	if owner != tenantID {
		return domain.ErrConnectionInUse
	}
	return nil
}
func (r *Tenants) ReleaseConnection(ctx context.Context, tenantID uint, connection string) error {
	if connection == r.shared {
		return nil
	}
	// Fenced transfer owns claim lifecycle. This key is a physical identity;
	// tenant.connection holds a named configuration profile instead.
	_, err := r.query(ctx).Where("tenant_id = ? AND connection = ?", tenantID, connection).Delete(&entities.DatabaseClaim{})
	return err
}
func (r *Tenants) StartMove(ctx context.Context, id uint, version uint64, target, identity string) error {
	if target == "" {
		return domain.ErrInvalid
	}
	if (target == r.shared) != (identity == "") || len(identity) > 100 {
		return domain.ErrInvalid
	}
	return r.transaction(ctx, func(tx orm.Query) error {
		if identity != "" {
			if _, err := tx.Exec("INSERT INTO tenant_database_claims (connection,tenant_id) VALUES (?,?) ON CONFLICT (connection) DO NOTHING", identity, id); err != nil {
				return conflict(err)
			}
			owner, err := claimOwner(tx, identity)
			if err != nil {
				return err
			}
			if owner != id {
				return domain.ErrConnectionInUse
			}
		}
		return affected(tx.Model(&entities.Tenant{}).
			Where("id = ? AND version = ? AND status = ? AND "+idle+" AND connection <> ?", id, version, domain.StatusActive, target).
			Update(map[string]any{"status": domain.StatusMoving, "pending_connection": target}))
	})
}
func (r *Tenants) Cutover(ctx context.Context, id uint, version uint64, target string) error {
	return affected(r.query(ctx).Model(&entities.Tenant{}).
		Where("id = ? AND version = ? AND status = ? AND pending_connection = ?", id, version, domain.StatusMoving, target).
		Update(map[string]any{"cleanup_connection": db.Raw("connection"), "connection": target, "pending_connection": "", "status": domain.StatusActive, "version": db.Raw("version + 1")}))
}
func (r *Tenants) ClearCleanup(ctx context.Context, id uint, connection, identity string) error {
	if connection == "" || (connection == r.shared) != (identity == "") {
		return domain.ErrInvalid
	}
	return r.transaction(ctx, func(tx orm.Query) error {
		if err := affected(tx.Model(&entities.Tenant{}).
			Where("id = ? AND cleanup_connection = ? AND status = ?", id, connection, domain.StatusActive).
			Update("cleanup_connection", "")); err != nil {
			return err
		}
		if identity != "" {
			if _, err := tx.Where("tenant_id = ? AND connection = ?", id, identity).Delete(&entities.DatabaseClaim{}); err != nil {
				return err
			}
		}
		return nil
	})
}
