package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/facades"
)

type CreateTenantRestoreClaims struct{}

func (*CreateTenantRestoreClaims) Signature() string {
	return "20261117000000_create_tenant_restore_claims"
}
func (*CreateTenantRestoreClaims) Up() error {
	s := facades.Schema()
	if s.HasTable("tenant_restore_claims") {
		return nil
	}
	return s.Create("tenant_restore_claims", func(t schema.Blueprint) {
		t.UnsignedBigInteger("tenant_id")
		t.Primary("tenant_id")
		t.String("operation_id", 128)
		t.BigInteger("claimed_at")
	})
}
func (*CreateTenantRestoreClaims) Down() error {
	return facades.Schema().DropIfExists("tenant_restore_claims")
}
