package landlord

import (
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/domain"
)

// AddTenantPrimaryDomains flags each tenant's primary domain. A partial unique
// index (SQLite and PostgreSQL; the schema builder has none) allows one
// primary per tenant. Tenants without one get their lexically first
// normalized host, the canonical host used before, so links do not change.
type AddTenantPrimaryDomains struct{}

const primaryDomainIndex = "tenant_domains_one_primary"

func (*AddTenantPrimaryDomains) Signature() string {
	return "20261116000000_add_tenant_primary_domains"
}

func (*AddTenantPrimaryDomains) Up() error {
	s := facades.Schema()
	exists, err := coredatabase.ColumnExists(s, "tenant_domains", "is_primary")
	if err != nil {
		return err
	}
	if !exists {
		if err = s.Table("tenant_domains", func(t schema.Blueprint) {
			t.Boolean("is_primary").Default(false)
		}); err != nil {
			return err
		}
	}
	// The migrator runs Up in a transaction; s.Orm().Query() is that transaction.
	if err = backfillPrimaryDomains(s.Orm().Query()); err != nil {
		return err
	}
	table := s.Orm().Config().Prefix + "tenant_domains"
	_, err = s.Orm().Query().Exec(`CREATE UNIQUE INDEX IF NOT EXISTS "` + s.Orm().Config().Prefix + primaryDomainIndex + `" ON "` + table + `" (tenant_id) WHERE is_primary`)
	return err
}

// backfillPrimaryDomains marks, for each tenant with domains but no primary,
// the domain CanonicalHost selects by the pre-primary rule. It is idempotent.
func backfillPrimaryDomains(query orm.Query) error {
	var rows []entities.Domain
	if err := query.Model(&entities.Domain{}).Order("tenant_id").Order("host").Get(&rows); err != nil {
		return err
	}
	byTenant := map[uint][]domain.Domain{}
	order := []uint{}
	for _, row := range rows {
		if _, seen := byTenant[row.TenantID]; !seen {
			order = append(order, row.TenantID)
		}
		byTenant[row.TenantID] = append(byTenant[row.TenantID], domain.Domain{Host: row.Host, Primary: row.IsPrimary})
	}
	for _, tenantID := range order {
		domains := byTenant[tenantID]
		if domain.PrimaryHost(domains) != "" {
			continue
		}
		canonical, ok := domain.CanonicalHost(domains)
		if !ok {
			continue
		}
		// Flag the stored row whose normalized host is the canonical one.
		for _, d := range domains {
			if normalized, err := domain.NormalizeHost(d.Host); err != nil || normalized != canonical {
				continue
			}
			if _, err := query.Model(&entities.Domain{}).Where("tenant_id = ? AND host = ?", tenantID, d.Host).Update("is_primary", true); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func (*AddTenantPrimaryDomains) Down() error {
	s := facades.Schema()
	if _, err := s.Orm().Query().Exec(`DROP INDEX IF EXISTS "` + s.Orm().Config().Prefix + primaryDomainIndex + `"`); err != nil {
		return err
	}
	exists, err := coredatabase.ColumnExists(s, "tenant_domains", "is_primary")
	if err != nil || !exists {
		return err
	}
	return s.Table("tenant_domains", func(t schema.Blueprint) { t.DropColumn("is_primary") })
}
