package storage

import (
	"context"
	"errors"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
)

func (m *Manager) TenantDatabase(ctx context.Context) (corecontracts.TenantDatabase, error) {
	scope := kernelscope.From(ctx)
	store, selected := contracts.Store(ctx)
	if scope.Tenant == 0 || !selected {
		return corecontracts.TenantDatabase{}, errors.New("a trusted tenant scope is required")
	}
	c, err := m.connectionCtx(ctx, store)
	if err != nil {
		return corecontracts.TenantDatabase{}, err
	}
	return corecontracts.TenantDatabase{DB: c.pool, Driver: c.config.Driver, Prefix: c.config.Prefix, Schema: c.config.Schema, TenantID: uint(scope.Tenant), Connection: store}, nil
}
