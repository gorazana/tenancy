package landlord

import (
	"github.com/gorazana/core/facades"

	"github.com/goravel/framework/contracts/database/schema"
)

// Landlord metadata is never migrated/copied with tenant-owned business data.
type CreateLandlordTenancyTables struct{}

// Signature identifies the landlord-owned tenancy schema.
func (*CreateLandlordTenancyTables) Signature() string {
	return "20261108000000_create_landlord_tenancy_tables"
}
func (*CreateLandlordTenancyTables) Up() error {
	s := facades.Schema()
	if !s.HasTable("tenants") {
		if err := s.Create("tenants", func(t schema.Blueprint) {
			t.ID()
			t.String("name", 200)
			t.String("slug", 63)
			t.Unique("slug")
			t.String("status", 20).Default("active")
			t.String("connection", 100)
			t.UnsignedBigInteger("version").Default(1)
			t.String("pending_connection", 100).Default("")
			t.String("cleanup_connection", 100).Default("")
		}); err != nil {
			return err
		}
	}
	if !s.HasTable("tenant_domains") {
		if err := s.Create("tenant_domains", func(t schema.Blueprint) {
			t.String("host", 253)
			t.Primary("host")
			t.UnsignedBigInteger("tenant_id")
			t.Index("tenant_id")
			t.Foreign("tenant_id").References("id").On("tenants").CascadeOnDelete()
		}); err != nil {
			return err
		}
	}
	if !s.HasTable("tenant_landlord_access") {
		if err := s.Create("tenant_landlord_access", func(t schema.Blueprint) {
			t.UnsignedBigInteger("tenant_id")
			t.UnsignedBigInteger("user_id")
			t.Primary("tenant_id", "user_id")
			t.Index("user_id")
			t.Foreign("tenant_id").References("id").On("tenants").CascadeOnDelete()
			t.Foreign("user_id").References("id").On("users").CascadeOnDelete()
		}); err != nil {
			return err
		}
	}
	if !s.HasTable("tenant_database_claims") {
		return s.Create("tenant_database_claims", func(t schema.Blueprint) {
			t.String("connection", 100)
			t.Primary("connection")
			t.UnsignedBigInteger("tenant_id")
			t.Index("tenant_id")
			t.Foreign("tenant_id").References("id").On("tenants").CascadeOnDelete()
		})
	}
	return nil
}
func (*CreateLandlordTenancyTables) Down() error {
	for _, name := range []string{"tenant_database_claims", "tenant_landlord_access", "tenant_domains", "tenants"} {
		if err := facades.Schema().DropIfExists(name); err != nil {
			return err
		}
	}
	return nil
}
