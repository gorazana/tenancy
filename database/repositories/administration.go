package repositories

import (
	"context"
	"time"

	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/database/db"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/database/mappers"
	"github.com/gorazana/tenancy/domain"
)

var _ contracts.AdministrationRepository = (*Tenants)(nil)

func (r *Tenants) SearchTenants(ctx context.Context, q contracts.TenantQuery) (contracts.TenantPage, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 {
		q.PerPage = 25
	}
	if q.PerPage > 100 {
		q.PerPage = 100
	}
	page := contracts.TenantPage{Tenants: []domain.Tenant{}, Page: q.Page, PerPage: q.PerPage}
	filtered := func() orm.Query {
		query := r.query(ctx).Model(&entities.Tenant{})
		if q.Search != "" {
			pattern := coredatabase.LikePattern(q.Search)
			query = query.Where("(LOWER(name) LIKE ? "+coredatabase.LikeEscape+" OR LOWER(slug) LIKE ? "+coredatabase.LikeEscape+")", pattern, pattern)
		}
		if q.Status != "" {
			query = query.Where("status = ?", q.Status)
		}
		if q.TierCode != "" {
			query = query.Where("tier_code = ?", q.TierCode)
		}
		if q.Ordinary {
			query = query.Where("COALESCE(purpose, '') = ''")
		}
		return query
	}
	total, err := filtered().Count()
	if err != nil {
		return page, err
	}
	page.Total = int(total)
	tenants, err := r.list(ctx, filtered().OrderByDesc("id").Limit(q.PerPage).Offset((q.Page-1)*q.PerPage))
	page.Tenants = tenants
	return page, err
}
func (r *Tenants) TenantDetails(ctx context.Context, id uint) (contracts.TenantDetails, error) {
	result := contracts.TenantDetails{Domains: []domain.Domain{}, Operators: []domain.Operator{}}
	tenant, err := r.Get(ctx, id)
	if err != nil {
		return result, err
	}
	result.Tenant = *tenant
	var domains []entities.Domain
	if err = r.query(ctx).Model(&entities.Domain{}).Where("tenant_id = ?", id).Order("host").Get(&domains); err != nil {
		return result, err
	}
	for _, d := range domains {
		result.Domains = append(result.Domains, mappers.DomainToDomain(d))
	}
	var operatorIDs []uint
	if err = r.query(ctx).Model(&entities.Membership{}).Where("tenant_id = ?", id).
		Order("user_id").Pluck("user_id", &operatorIDs); err != nil {
		return result, err
	}
	if len(operatorIDs) > 0 {
		// One batch preserves membership order, includes suspended operators for
		// administration, and omits deleted accounts without touching auth data.
		// Without security.accounts, operators are listed by id only.
		accounts, bound, err := r.operators(ctx, operatorIDs)
		if err != nil {
			return result, err
		}
		for _, userID := range operatorIDs {
			if account, ok := accounts[userID]; ok {
				result.Operators = append(result.Operators, domain.Operator{UserID: userID, Name: account.Name, Email: account.Email})
			} else if !bound {
				result.Operators = append(result.Operators, domain.Operator{UserID: userID})
			}
		}
	}
	if tenant.TierCode != "" {
		var tiers []entities.Tier
		if err = r.query(ctx).Model(&entities.Tier{}).Where("code = ?", tenant.TierCode).Limit(1).Get(&tiers); err != nil {
			return result, err
		}
		if len(tiers) > 0 {
			tier := mappers.TierToDomain(tiers[0])
			result.Tier = &tier
		}
	}
	return result, nil
}
func (r *Tenants) UpdateTenant(ctx context.Context, id uint, in contracts.TenantInput) error {
	// Application owns the exclusive tenant lock; SQL also fences transfer journals.
	return affected(r.query(ctx).Model(&entities.Tenant{}).Where("id = ? AND status <> ? AND "+idle, id, domain.StatusMoving).
		Update(map[string]any{"name": in.Name, "slug": in.Slug, "tier_code": in.TierCode, "license_status": in.LicenseStatus, "license_starts_at": in.LicenseStartsAt, "license_ends_at": in.LicenseEndsAt, "version": db.Raw("version + 1")}))
}
func (r *Tenants) ArchiveTenant(ctx context.Context, id uint, archive bool) error {
	tenants := r.query(ctx).Model(&entities.Tenant{})
	if archive {
		return affected(tenants.Where("id = ? AND status <> ? AND "+idle, id, domain.StatusMoving).
			Update(map[string]any{"archived_at": time.Now().UTC(), "status": domain.StatusArchived, "version": db.Raw("version + 1")}))
	}
	// Restore to suspended so restoring archived data never silently enables service.
	return affected(tenants.Where("id = ? AND status = ? AND "+idle, id, domain.StatusArchived).
		Update(map[string]any{"archived_at": nil, "status": domain.StatusSuspended, "version": db.Raw("version + 1")}))
}
func (r *Tenants) Tiers(ctx context.Context) ([]domain.Tier, error) {
	var tiers []entities.Tier
	if err := r.query(ctx).Model(&entities.Tier{}).Order("name").Order("code").Get(&tiers); err != nil {
		return nil, err
	}
	return mappers.TiersToDomain(tiers), nil
}
func (r *Tenants) SaveTier(ctx context.Context, in contracts.TierInput) error {
	err := r.transaction(ctx, func(tx orm.Query) error {
		// INSERT … ON CONFLICT is not expressible by the builder.
		tier := mappers.TierToEntity(in.Code, in.Name, in.Description, in.Active)
		if _, err := tx.Exec("INSERT INTO tenant_tiers (code,name,description,active) VALUES (?,?,?,?) ON CONFLICT(code) DO UPDATE SET name=excluded.name,description=excluded.description,active=excluded.active", tier.Code, tier.Name, tier.Description, tier.Active); err != nil {
			return err
		}
		if in.Server != nil {
			return saveTierServer(tx, in.Code, *in.Server)
		}
		return nil
	})
	return conflict(err)
}
func (r *Tenants) DeleteTier(ctx context.Context, code string) error {
	return affected(r.query(ctx).Where("code = ? AND NOT EXISTS (SELECT 1 FROM tenants WHERE tier_code = ?)", code, code).Delete(&entities.Tier{}))
}

// RemoveDomain never deletes the primary domain while the tenant has another;
// the use case reports that refusal precisely, this guard keeps it atomic.
func (r *Tenants) RemoveDomain(ctx context.Context, id uint, host string) error {
	return affected(r.query(ctx).Where("tenant_id = ? AND host = ?", id, host).
		Where("(NOT is_primary OR NOT EXISTS (SELECT 1 FROM tenant_domains AS other WHERE other.tenant_id = ? AND other.host <> ?))", id, host).Delete(&entities.Domain{}))
}

var _ contracts.ProfileRepository = (*Tenants)(nil)

// Profile returns the stored profile, or an empty one when none was saved.
func (r *Tenants) Profile(ctx context.Context, id uint) (domain.Profile, error) {
	var profiles []entities.Profile
	if err := r.query(ctx).Model(&entities.Profile{}).Where("tenant_id = ?", id).Limit(1).Get(&profiles); err != nil {
		return domain.Profile{}, err
	}
	if len(profiles) == 0 {
		return domain.Profile{}, nil
	}
	return mappers.ProfileToDomain(profiles[0]), nil
}

// SaveProfile replaces the profile details and keeps the stored logo path.
func (r *Tenants) SaveProfile(ctx context.Context, id uint, p domain.Profile) error {
	now := time.Now().Unix()
	values := mappers.ProfileDetails(p)
	values["updated_at"] = now
	result, err := r.query(ctx).Model(&entities.Profile{}).Where("tenant_id = ?", id).Update(values)
	if err != nil {
		return err
	}
	if result.RowsAffected > 0 {
		return nil
	}
	return r.query(ctx).Create(mappers.ProfileToEntity(id, p, now))
}

// SetLogo records the stored logo file ("" removes it), creating the profile if needed.
func (r *Tenants) SetLogo(ctx context.Context, id uint, path string) error {
	now := time.Now().Unix()
	result, err := r.query(ctx).Model(&entities.Profile{}).Where("tenant_id = ?", id).Update(map[string]any{"logo_path": path, "updated_at": now})
	if err != nil {
		return err
	}
	if result.RowsAffected > 0 {
		return nil
	}
	return r.query(ctx).Create(&entities.Profile{TenantID: id, LogoPath: path, UpdatedAt: now})
}

// DatabaseOwners maps every connection a tenant uses, is moving to or is
// cleaning up to that tenant's ID.
func (r *Tenants) DatabaseOwners(ctx context.Context) (map[string]uint, error) {
	var tenants []entities.Tenant
	if err := r.query(ctx).Model(&entities.Tenant{}).Select("id", "connection", "pending_connection", "cleanup_connection").Get(&tenants); err != nil {
		return nil, err
	}
	owners := map[string]uint{}
	for _, t := range tenants {
		for _, name := range []string{t.Connection, t.PendingConnection, t.CleanupConnection} {
			if name != "" {
				owners[name] = t.ID
			}
		}
	}
	return owners, nil
}

// Databases lists recorded isolated databases, oldest first.
func (r *Tenants) Databases(ctx context.Context) ([]domain.Database, error) {
	var rows []entities.Database
	if err := r.query(ctx).Model(&entities.Database{}).Order("created_at").Order("id").Get(&rows); err != nil {
		return nil, err
	}
	var databases []domain.Database
	for _, d := range rows {
		databases = append(databases, mappers.DatabaseToDomain(d))
	}
	return databases, nil
}

// DatabaseByConnection reads one recorded database through the unique
// connection index instead of listing the whole registry.
func (r *Tenants) DatabaseByConnection(ctx context.Context, connection string) (domain.Database, error) {
	var rows []entities.Database
	if err := r.query(ctx).Model(&entities.Database{}).Where("connection = ?", connection).Limit(1).Get(&rows); err != nil {
		return domain.Database{}, err
	}
	if len(rows) == 0 {
		return domain.Database{}, domain.ErrNotFound
	}
	return mappers.DatabaseToDomain(rows[0]), nil
}

// AddDatabase records a newly created isolated database.
func (r *Tenants) AddDatabase(ctx context.Context, d domain.Database) error {
	return r.query(ctx).Create(mappers.DatabaseToEntity(d))
}

// RemoveDatabase forgets a dropped isolated database.
func (r *Tenants) RemoveDatabase(ctx context.Context, id string) error {
	_, err := r.query(ctx).Where("id = ?", id).Delete(&entities.Database{})
	return err
}

// TierServers maps tier codes to their default server for isolated databases.
func (r *Tenants) TierServers(ctx context.Context) (map[string]string, error) {
	var rows []entities.TierServer
	if err := r.query(ctx).Model(&entities.TierServer{}).Get(&rows); err != nil {
		return nil, err
	}
	servers := map[string]string{}
	for _, row := range rows {
		servers[row.TierCode] = row.Server
	}
	return servers, nil
}

// SetTierServer sets a tier's default server; "" or "main" clears it.
func (r *Tenants) SetTierServer(ctx context.Context, code, server string) error {
	return saveTierServer(r.query(ctx), code, server)
}

func saveTierServer(query orm.Query, code, server string) error {
	if server == "" || server == "main" {
		_, err := query.Where("tier_code = ?", code).Delete(&entities.TierServer{})
		return err
	}
	// An atomic upsert: INSERT … ON CONFLICT is not expressible by the builder.
	_, err := query.Exec("INSERT INTO tenant_tier_servers (tier_code, server) VALUES (?,?) ON CONFLICT(tier_code) DO UPDATE SET server=excluded.server", code, server)
	return err
}

// IdentityOwner returns the tenant that claimed a storage identity, or 0.
func (r *Tenants) IdentityOwner(ctx context.Context, identity string) (uint, error) {
	return claimOwner(r.query(ctx), identity)
}
