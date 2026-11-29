package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
)

// AddTenantPurpose records what a tenant is for (CMS-PLAT-01). Ordinary
// tenants keep an empty purpose; "platform_site" marks the one reserved
// tenant that holds the landlord's public site. A partial unique index
// (SQLite and PostgreSQL; the schema builder has none) allows at most one
// tenant per non-empty purpose. Up is idempotent.
type AddTenantPurpose struct{}

const tenantPurposeIndex = "tenants_one_per_purpose"

func (*AddTenantPurpose) Signature() string { return "20261118000000_add_tenant_purpose" }

func (*AddTenantPurpose) Up() error {
	s := facades.Schema()
	exists, err := coredatabase.ColumnExists(s, "tenants", "purpose")
	if err != nil {
		return err
	}
	if !exists {
		if err = s.Table("tenants", func(t schema.Blueprint) {
			t.String("purpose", 32).Default("")
		}); err != nil {
			return err
		}
	}
	prefix := s.Orm().Config().Prefix
	_, err = s.Orm().Query().Exec(`CREATE UNIQUE INDEX IF NOT EXISTS "` + prefix + tenantPurposeIndex + `" ON "` + prefix + `tenants" (purpose) WHERE purpose <> ''`)
	return err
}

func (*AddTenantPurpose) Down() error {
	s := facades.Schema()
	prefix := s.Orm().Config().Prefix
	if _, err := s.Orm().Query().Exec(`DROP INDEX IF EXISTS "` + prefix + tenantPurposeIndex + `"`); err != nil {
		return err
	}
	if s.HasColumn("tenants", "purpose") {
		return s.DropColumns("tenants", []string{"purpose"})
	}
	return nil
}
