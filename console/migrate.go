package console

import (
	"errors"
	"github.com/goravel/framework/contracts/console"
	"github.com/goravel/framework/contracts/console/command"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/usecases"
)

type Migrate struct{}

func (*Migrate) Signature() string { return "tenant:migrate" }
func (*Migrate) Description() string {
	return "Run landlord migrations or registered tenant-store migrations"
}
func (*Migrate) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.IntFlag{Name: "tenant", Usage: "Migrate one tenant by ID"},
		&command.BoolFlag{Name: "all", Usage: "Migrate shared storage and every tenant connection"},
		&command.BoolFlag{Name: "landlord", Usage: "Run ordinary landlord migrations only"},
	}}
}
func (*Migrate) Handle(ctx console.Context) error {
	id := ctx.OptionInt("tenant")
	all := ctx.OptionBool("all")
	landlord := ctx.OptionBool("landlord")
	count := 0
	if id > 0 {
		count++
	}
	if all {
		count++
	}
	if landlord {
		count++
	}
	if count != 1 || id < 0 {
		return errors.New("choose exactly one of --tenant ID, --all or --landlord")
	}
	if landlord {
		return facades.Artisan().Call("migrate")
	}
	repo, err := facades.Resolve[contracts.Repository](contracts.RepositoryBinding)
	if err != nil {
		return err
	}
	storage, err := facades.Resolve[contracts.Storage](contracts.StorageBinding)
	if err != nil {
		return err
	}
	locks, err := facades.Resolve[contracts.Locks](contracts.LocksBinding)
	if err != nil {
		return err
	}
	migrate := usecases.NewMigrate(repo, storage, locks)
	if all {
		err = migrate.All(ctx)
		if err == nil {
			// New modules' permissions appear in every tenant, but nothing is
			// granted: owners keep explicit-grant semantics (UX-01).
			err = installAll(ctx, false)
		}
	} else {
		err = migrate.Execute(ctx, uint(id))
	}
	if err == nil {
		ctx.Success("Tenant migrations completed.")
	}
	return err
}
