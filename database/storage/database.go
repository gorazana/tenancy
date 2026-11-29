package storage

import (
	"context"
	"errors"
	corecontracts "github.com/gorazana/core/contracts"
)

func (m *Manager) TenantDatabase(ctx context.Context) (corecontracts.TenantDatabase, error) {
	scope, ok := corecontracts.TenantScopeFrom(ctx)
	if !ok {
		return corecontracts.TenantDatabase{}, errors.New("a trusted tenant scope is required")
	}
	c, err := m.connectionCtx(ctx, scope.Connection)
	if err != nil {
		return corecontracts.TenantDatabase{}, err
	}
	return corecontracts.TenantDatabase{DB: c.pool, Driver: c.config.Driver, Prefix: c.config.Prefix, Schema: c.config.Schema, TenantID: scope.TenantID, Connection: scope.Connection}, nil
}
