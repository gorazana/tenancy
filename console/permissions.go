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

// Permissions installs every registered tenant permission catalogue
// (core/module TenantPermissions) in existing tenants: for upgrades and
// newly added modules. It is idempotent. Without --grant-owner nothing is
// granted: new permissions appear in the tenant and its owner grants them
// explicitly; with it, they are added to the owner role (never removed).
type Permissions struct{}

func (*Permissions) Signature() string { return "tenant:permissions" }
func (*Permissions) Description() string {
	return "Install every registered tenant permission catalogue in one or all tenants"
}
func (*Permissions) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.IntFlag{Name: "tenant", Usage: "Install for one tenant by ID"},
		&command.BoolFlag{Name: "all", Usage: "Install for every tenant"},
		&command.BoolFlag{Name: "grant-owner", Usage: "Also grant them to each tenant's owner role"},
	}}
}

func (*Permissions) Handle(ctx console.Context) error {
	id, all := ctx.OptionInt("tenant"), ctx.OptionBool("all")
	if (id > 0) == all || id < 0 {
		return errors.New("choose exactly one of --tenant ID or --all")
	}
	grant := ctx.OptionBool("grant-owner")
	if all {
		return installAll(ctx, grant)
	}
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	added, err := permissions.Execute(context.Background(), uint(id), grant)
	if err != nil {
		return fmt.Errorf("tenant %d: %w", id, err)
	}
	ctx.Success(fmt.Sprintf("Tenant %d: %d new permissions installed.", id, added))
	return nil
}

// installAll is shared with tenant:migrate --all, which never grants.
func installAll(ctx console.Context, grant bool) error {
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	results, err := permissions.All(context.Background(), grant)
	added := 0
	for _, result := range results {
		added += result.Added
	}
	if err != nil {
		return err
	}
	ctx.Success(fmt.Sprintf("Tenant permissions installed: %d new across %d tenants.", added, len(results)))
	return nil
}
