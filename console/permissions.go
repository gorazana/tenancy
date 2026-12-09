package console

import (
	"context"
	"errors"
	"fmt"

	"github.com/goravel/framework/contracts/console"
	"github.com/goravel/framework/contracts/console/command"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/usecases"
)

// Permissions syncs every installed module's declared permissions into
// existing tenants' catalogues (core authz.SyncCatalogues in each tenant's
// scope): for upgrades and newly added modules. It is idempotent and grants
// nothing: a tenant's owner holds every synced permission (ADR-23 R43);
// other accounts hold only what they are granted.
type Permissions struct{}

func (*Permissions) Signature() string { return "tenant:permissions" }
func (*Permissions) Description() string {
	return "Sync every installed module's permissions into one or all tenants"
}
func (*Permissions) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.IntFlag{Name: "tenant", Usage: "Sync one tenant by ID"},
		&command.BoolFlag{Name: "all", Usage: "Sync every tenant"},
	}}
}

func (*Permissions) Handle(ctx console.Context) error {
	id, all := ctx.OptionInt("tenant"), ctx.OptionBool("all")
	if (id > 0) == all || id < 0 {
		return errors.New("choose exactly one of --tenant ID or --all")
	}
	if all {
		return installAll(ctx)
	}
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	if err := permissions.Execute(context.Background(), uint(id)); err != nil {
		return fmt.Errorf("tenant %d: %w", id, err)
	}
	ctx.Success(fmt.Sprintf("Tenant %d: permissions synced.", id))
	return nil
}

// installAll is shared with tenant:migrate --all.
func installAll(ctx console.Context) error {
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	synced, err := permissions.All(context.Background())
	if err != nil {
		return err
	}
	ctx.Success(fmt.Sprintf("Tenant permissions synced across %d tenants.", len(synced)))
	return nil
}
