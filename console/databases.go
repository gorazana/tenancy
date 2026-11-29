package console

import (
	"fmt"

	"github.com/goravel/framework/contracts/console"
	"github.com/goravel/framework/contracts/console/command"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/usecases"
)

// Databases checks every isolated tenant database: its server must still be
// configured and point at the same database its tenant was moved into. It
// exits with an error on any problem, so deploys can gate on it.
type Databases struct{}

func (*Databases) Signature() string { return "tenant:databases" }
func (*Databases) Description() string {
	return "Check isolated tenant databases (removed or repointed servers); --prune deletes unused ones"
}
func (*Databases) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.BoolFlag{Name: "prune", Usage: "Delete isolated databases no tenant uses"},
	}}
}
func (*Databases) Handle(ctx console.Context) error {
	databases, err := facades.Resolve[*usecases.Databases]("tenancy.databases")
	if err != nil {
		return err
	}
	if ctx.OptionBool("prune") {
		pruned, err := databases.Prune(ctx)
		if err != nil {
			return err
		}
		ctx.Info(fmt.Sprintf("Deleted %d unused isolated %s.", pruned, map[bool]string{true: "database", false: "databases"}[pruned == 1]))
	}
	problems, err := databases.Health(ctx, true)
	if err != nil {
		return err
	}
	if len(problems) == 0 {
		ctx.Success("All isolated tenant databases are reachable on their configured servers.")
		return nil
	}
	danger := 0
	for _, problem := range problems {
		line := fmt.Sprintf("%s (server %s, tenant %d): %s", problem.Database.ID, problem.Database.Server, problem.Tenant, problem.Message)
		if problem.Severity == "danger" {
			danger++
			ctx.Error(line)
		} else {
			ctx.Warning(line)
		}
	}
	if danger > 0 {
		return fmt.Errorf("%d isolated tenant %s cannot be opened", danger, map[bool]string{true: "database", false: "databases"}[danger == 1])
	}
	return nil
}
