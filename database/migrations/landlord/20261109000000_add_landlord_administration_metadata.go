package landlord

import (
	"github.com/goravel/framework/contracts/database/schema"
	"github.com/gorazana/core/facades"
)

type AddLandlordAdministrationMetadata struct{}

func (*AddLandlordAdministrationMetadata) Signature() string {
	return "20261109000000_add_landlord_administration_metadata"
}
func (*AddLandlordAdministrationMetadata) Up() error {
	s := facades.Schema()
	if !s.HasTable("tenant_tiers") {
		if err := s.Create("tenant_tiers", func(t schema.Blueprint) {
			t.String("code", 63)
			t.Primary("code")
			t.String("name", 200)
			t.Text("description")
			t.Boolean("active").Default(true)
		}); err != nil {
			return err
		}
	}
	for _, column := range []string{"tier_code", "license_status", "license_starts_at", "license_ends_at", "archived_at"} {
		if s.HasColumn("tenants", column) {
			continue
		}
		if err := s.Table("tenants", func(t schema.Blueprint) {
			switch column {
			case "tier_code":
				t.String(column, 63).Default("")
			case "license_status":
				t.String(column, 20).Default("active")
			default:
				t.TimestampTz(column).Nullable()
			}
		}); err != nil {
			return err
		}
	}
	return nil
}
func (*AddLandlordAdministrationMetadata) Down() error {
	s := facades.Schema()
	for _, column := range []string{"archived_at", "license_ends_at", "license_starts_at", "license_status", "tier_code"} {
		if s.HasColumn("tenants", column) {
			if err := s.DropColumns("tenants", []string{column}); err != nil {
				return err
			}
		}
	}
	return s.DropIfExists("tenant_tiers")
}
