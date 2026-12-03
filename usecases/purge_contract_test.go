package usecases

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gorazana/core/contracts/tenancy/contracttest"
	kernelscope "github.com/gorazana/core/kernel/scope"
)

func TestPurgeContract(t *testing.T) {
	contracttest.StorePurges(t, func(t *testing.T, scenario contracttest.Scenario) contracttest.Fixture {
		t.Helper()
		purges, tenants, locks, store := purgeFixture()
		observedLocks := &purgeContractLocks{inner: locks, held: map[string]bool{}}
		physical := &purgeContractStorage{purgeStore: store, uninspected: slices.Clone(scenario.Uninspected), failed: scenario.StoreFailure}
		purges.Locks, purges.Storage = observedLocks, physical
		for i := range tenants.tenants {
			if kernelscope.TenantID(tenants.tenants[i].ID) == scenario.BlockedTenant {
				tenants.tenants[i].PendingConnection = "tdb_target"
			}
		}
		if scenario.EmptyShared {
			for table := range store.rows["shared"] {
				store.rows["shared"][table] = map[uint]int64{}
			}
		}
		purges.Configured = func() []string {
			names := slices.Clone(scenario.Uninspected)
			if scenario.StoreFailure != nil {
				names = append(names, "broken")
			}
			return names
		}
		request := purgeRequest
		request.Tables = slices.Clone(request.Tables)
		request.Migrations = slices.Clone(request.Migrations)
		request.AcceptUninspected = slices.Clone(request.AcceptUninspected)
		return contracttest.Fixture{
			Service: purges,
			Request: request,
			Snapshot: func() contracttest.State {
				rows := map[string]map[string]map[kernelscope.TenantID]int64{}
				for connection, tables := range store.rows {
					rows[connection] = map[string]map[kernelscope.TenantID]int64{}
					for table, tenants := range tables {
						rows[connection][table] = map[kernelscope.TenantID]int64{}
						for tenant, count := range tenants {
							rows[connection][table][kernelscope.TenantID(tenant)] = count
						}
					}
				}
				return contracttest.State{Rows: rows, Writes: physical.writes}
			},
			Lock: func(tenant kernelscope.TenantID) (bool, bool) {
				exclusive, held := observedLocks.held[lockKey(uint(tenant))]
				return held, exclusive
			},
			ClearBlock: func() {
				for i := range tenants.tenants {
					if kernelscope.TenantID(tenants.tenants[i].ID) == scenario.BlockedTenant {
						tenants.tenants[i].PendingConnection = ""
					}
				}
			},
		}
	})
}

// These decorators observe the existing fixture's locks and physical calls;
// they do not replace its row deletion, scope or table-order behavior.
type purgeContractLocks struct {
	inner *purgeLocks
	held  map[string]bool
}

func (l *purgeContractLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	ctx, release, err := l.inner.Acquire(ctx, key, exclusive)
	if err != nil {
		return ctx, nil, err
	}
	l.held[key] = exclusive
	return ctx, func() {
		delete(l.held, key)
		release()
	}, nil
}

type purgeContractStorage struct {
	*purgeStore
	uninspected []string
	failed      error
	writes      int
}

func (s *purgeContractStorage) Engine(connection string) (string, error) {
	if slices.Contains(s.uninspected, connection) {
		return "", errors.New("test store cannot be opened")
	}
	return s.purgeStore.Engine(connection)
}

func (s *purgeContractStorage) ModuleRows(ctx context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	if connection == "broken" && s.failed != nil {
		return nil, s.failed
	}
	return s.purgeStore.ModuleRows(ctx, connection, tenant, tables)
}

func (s *purgeContractStorage) PurgeModuleRows(ctx context.Context, connection string, tenant uint, tables []string) (map[string]int64, error) {
	s.writes++
	return s.purgeStore.PurgeModuleRows(ctx, connection, tenant, tables)
}

func (s *purgeContractStorage) DropModuleTables(ctx context.Context, connection string, tables, migrations []string) ([]string, map[string]int64, error) {
	s.writes++
	return s.purgeStore.DropModuleTables(ctx, connection, tables, migrations)
}
