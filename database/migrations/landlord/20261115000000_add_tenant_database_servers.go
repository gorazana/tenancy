package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/facades"
)

// AddTenantDatabaseServers records which server holds each isolated tenant
// database and each tier's default server for new isolated databases.
type AddTenantDatabaseServers struct{}

func (*AddTenantDatabaseServers) Signature() string {
	return "20261115000000_add_tenant_database_servers"
}

func (*AddTenantDatabaseServers) Up() error {
	s := facades.Schema()
	if !s.HasColumn("tenant_databases", "server") {
		if err := s.Table("tenant_databases", func(t schema.Blueprint) {
			t.String("server", 32).Default("main")
		}); err != nil {
			return err
		}
	}
	if s.HasTable("tenant_tier_servers") {
		return nil
	}
	return s.Create("tenant_tier_servers", func(t schema.Blueprint) {
		t.String("tier_code", 63)
		t.Primary("tier_code")
		t.String("server", 32)
		t.Foreign("tier_code").References("code").On("tenant_tiers").CascadeOnDelete()
	})
}

func (*AddTenantDatabaseServers) Down() error {
	s := facades.Schema()
	if err := s.DropIfExists("tenant_tier_servers"); err != nil {
		return err
	}
	if s.HasColumn("tenant_databases", "server") {
		return s.Table("tenant_databases", func(t schema.Blueprint) { t.DropColumn("server") })
	}
	return nil
}
