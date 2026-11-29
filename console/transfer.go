package console

import (
	"errors"

	"github.com/goravel/framework/contracts/console"
	"github.com/goravel/framework/contracts/console/command"

	coreconsole "github.com/gorazana/core/console"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/usecases"
)

// Transfer moves a tenant between stores. The move runs on its own context
// rather than the console one, so SIGINT/SIGTERM does not abort it at once:
// Shutdown (console.Shutdownable) waits within Goravel's 30-second window
// and cancels it only at the deadline. Moves are journaled; an interrupted
// one resumes with the same command.
type Transfer struct{ drain coreconsole.Drain }

var _ console.Shutdownable = (*Transfer)(nil)

func (*Transfer) Signature() string { return "tenant:transfer" }
func (*Transfer) Description() string {
	return "Move a tenant to a new isolated database (--connection=new), the shared or a configured connection, or resume its recorded move"
}
func (*Transfer) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.IntFlag{Name: "tenant", Usage: "Tenant ID"},
		&command.StringFlag{Name: "connection", Usage: "new, or a destination connection name"},
	}}
}
func (t *Transfer) Handle(ctx console.Context) error {
	id := ctx.OptionInt("tenant")
	target := ctx.Option("connection")
	if id <= 0 || target == "" {
		return errors.New("--tenant ID and --connection NAME are required")
	}
	databases, err := facades.Resolve[*usecases.Databases]("tenancy.databases")
	if err != nil {
		return err
	}
	_, work, finish := t.drain.Start()
	defer finish()
	connection, err := databases.Transfer(work, uint(id), target)
	if err != nil {
		return err
	}
	ctx.Success("Tenant transfer completed; it now uses " + connection + ".")
	return nil
}

// Shutdown waits for the move in progress; at the deadline it cancels it.
func (t *Transfer) Shutdown(ctx console.Context) error {
	if err := t.drain.Shutdown(ctx); err != nil {
		return errors.New("tenant transfer interrupted; run tenant:transfer again with the same --tenant to resume it")
	}
	return nil
}
