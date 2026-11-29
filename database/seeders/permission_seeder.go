package seeders

import (
	coreauthz "github.com/gorazana/core/authz"
	"github.com/gorazana/core/contracts"
)

type PermissionSeeder struct {
	Definitions []contracts.PermissionDefinition
}

func (*PermissionSeeder) Signature() string { return "TenancyPermissionSeeder" }
func (s *PermissionSeeder) Run() error      { return coreauthz.SeedPermissions(s.Definitions) }
