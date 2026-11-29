package usecases

import (
	"context"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type Migrate struct {
	Recorder
	tenants contracts.Repository
	storage contracts.Storage
	locks   contracts.Locks
}

func NewMigrate(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks) *Migrate {
	return &Migrate{tenants: tenants, storage: storage, locks: locks}
}
func (a *Migrate) Execute(ctx context.Context, id uint) error {
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return err
	}
	defer release()
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" {
		return domain.ErrBusy
	}
	return a.done(ctx, "database.migrated", "tenant", id, tenant.Name, a.storage.Migrate(ctx, tenant.Connection), nil, nil)
}
func (a *Migrate) All(ctx context.Context) error {
	// Include shared storage even before the first tenant has been created.
	if err := a.storage.Migrate(ctx, a.storage.SharedConnection()); err != nil {
		return err
	}
	tenants, err := a.tenants.List(ctx)
	if err != nil {
		return err
	}
	for _, tenant := range tenants {
		if err = a.Execute(ctx, tenant.ID); err != nil {
			return err
		}
	}
	return nil
}

// Pending counts tenant migrations not yet applied to the tenant's database.
// ok is false when the storage cannot report it.
func (a *Migrate) Pending(ctx context.Context, id uint) (pending int, ok bool) {
	counter, can := a.storage.(interface {
		Pending(context.Context, string) (int, error)
	})
	if !can {
		return 0, false
	}
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return 0, false
	}
	pending, err = counter.Pending(ctx, tenant.Connection)
	return pending, err == nil
}
