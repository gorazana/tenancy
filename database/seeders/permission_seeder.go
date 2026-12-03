package seeders

import (
	coreauthz "github.com/gorazana/core/authz"
	"github.com/gorazana/core/contracts/security"
)

type PermissionSeeder struct {
	Definitions []security.Permission
}

func (*PermissionSeeder) Signature() string { return "TenancyPermissionSeeder" }
func (s *PermissionSeeder) Run() error      { return coreauthz.SeedPermissions("tenancy", s.Definitions) }
