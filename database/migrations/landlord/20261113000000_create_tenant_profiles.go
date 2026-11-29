package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/facades"
)

// CreateTenantProfiles stores each tenant's optional profile and logo reference.
type CreateTenantProfiles struct{}

func (*CreateTenantProfiles) Signature() string { return "20261113000000_create_tenant_profiles" }

func (*CreateTenantProfiles) Up() error {
	s := facades.Schema()
	if s.HasTable("tenant_profiles") {
		return nil
	}
	return s.Create("tenant_profiles", func(t schema.Blueprint) {
		t.UnsignedBigInteger("tenant_id")
		t.Primary("tenant_id")
		t.Text("address").Default("")
		for _, column := range []struct {
			name   string
			length int
		}{{"city", 120}, {"region", 120}, {"postal_code", 32}, {"country", 120}, {"phone", 40}, {"email", 254}, {"website", 255}, {"contact", 120}, {"motto", 200}, {"logo_path", 255}} {
			t.String(column.name, column.length).Default("")
		}
		t.BigInteger("updated_at").Default(0)
		t.Foreign("tenant_id").References("id").On("tenants").CascadeOnDelete()
	})
}

func (*CreateTenantProfiles) Down() error { return facades.Schema().DropIfExists("tenant_profiles") }
