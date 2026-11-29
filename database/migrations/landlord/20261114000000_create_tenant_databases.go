package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/facades"
)

// CreateTenantDatabases records isolated tenant databases created by the
// platform. Ownership is the tenant whose connection points at one.
type CreateTenantDatabases struct{}

func (*CreateTenantDatabases) Signature() string { return "20261114000000_create_tenant_databases" }

func (*CreateTenantDatabases) Up() error {
	s := facades.Schema()
	if s.HasTable("tenant_databases") {
		return nil
	}
	return s.Create("tenant_databases", func(t schema.Blueprint) {
		t.String("id", 36)
		t.Primary("id")
		t.String("connection", 100)
		t.Unique("connection")
		t.String("engine", 20)
		t.String("location", 500)
		t.BigInteger("created_at").Default(0)
	})
}

func (*CreateTenantDatabases) Down() error { return facades.Schema().DropIfExists("tenant_databases") }
