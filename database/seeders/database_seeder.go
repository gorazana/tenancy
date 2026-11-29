package seeders

import (
	"github.com/goravel/framework/contracts/database/seeder"
	"github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
)

type DatabaseSeeder struct {
	Permissions []contracts.PermissionDefinition
}

func (*DatabaseSeeder) Signature() string { return "TenancyDatabaseSeeder" }
func (s *DatabaseSeeder) Run() error {
	return facades.Seeder().CallOnce([]seeder.Seeder{&PermissionSeeder{Definitions: s.Permissions}})
}
