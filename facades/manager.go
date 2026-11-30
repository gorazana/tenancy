// Package facades provides typed access to Tenancy services in a booted application.
package facades

import (
	corefacades "github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/providers"
)

// Manager resolves the application's tenant database manager.
func Manager() (*storage.Manager, error) {
	return corefacades.Resolve[*storage.Manager](providers.ManagerBinding)
}
