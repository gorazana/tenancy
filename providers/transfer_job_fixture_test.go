package providers

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/foundation"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/kernel/subject"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/module/manifest"
	"github.com/gorazana/tenancy/usecases"
)

func prepareTransferJob(t *testing.T) (*foundation.Application, *module.Registry) {
	t.Helper()
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	cfg := frameworkconfig.NewApplication(filepath.Join(t.TempDir(), "missing.env"))
	cfg.Add("core.capabilities", map[string]string{})
	app := &foundation.Application{Container: foundation.NewContainer()}
	app.Instance(binding.Config, cfg)
	core := module.New([]byte(fmt.Sprintf(`{"schema":2,"key":"core","package":%q,"version":%q,"core":%q,"title":"Core","summary":"Job fixture"}`, manifest.CorePackage, module.CoreVersion, "^"+module.CoreVersion)))
	tenancy := module.New([]byte(fmt.Sprintf(`{"schema":2,"key":"tenancy","package":"github.com/gorazana/tenancy","version":"0.6.0","core":%q,"title":"Tenancy","summary":"Job fixture"}`, "^"+module.CoreVersion)))
	r := module.NewRegistry(core, tenancy)
	module.Bind(app, r)
	r.Providers(cfg)
	fixture := &transferCheckerFixture{}
	app.Instance(security.PermissionsBinding, fixture)
	jobs.Jobs.Add(module.For(app, "tenancy"), transferJob(app, fixture.Allows))
	return app, r
}

func transferJobApp(t *testing.T) (*foundation.Application, *module.Registry) {
	t.Helper()
	app, r := prepareTransferJob(t)
	if err := r.Finalize(); err != nil {
		t.Fatal(err)
	}
	return app, r
}

func registeredTransfer(t *testing.T, r *module.Registry) func(context.Context, usecases.TransferPayload) error {
	t.Helper()
	definition, found := jobs.Jobs.Get(r, usecases.TransferJob)
	if !found {
		t.Fatal("transfer job was not registered")
	}
	handle, ok := definition.Handle.(func(context.Context, usecases.TransferPayload) error)
	if !ok {
		t.Fatalf("transfer handler lost its typed payload: %T", definition.Handle)
	}
	return handle
}

type transferGrants struct {
	allow bool
	calls int
	err   error
}

// Allows answers for the actor and tenant in ctx's scope, as
// security.Permissions does.
func (g *transferGrants) Allows(ctx context.Context, permission string, _ ...subject.Ref) (bool, error) {
	g.calls++
	current := scope.From(ctx)
	return g.allow && current.Actor.ID == 41 && current.Tenant == 0 && permission == "tenancy.databases.transfer", g.err
}

type transferCheckerFixture struct {
	security.Permissions
	grants *transferGrants
}

func (f *transferCheckerFixture) Allows(ctx context.Context, permission string, refs ...subject.Ref) (bool, error) {
	if f.grants == nil {
		return false, nil
	}
	return f.grants.Allows(ctx, permission, refs...)
}

func allowTransfer(t *testing.T, app *foundation.Application, grants *transferGrants) {
	t.Helper()
	fixture, err := makeService[*transferCheckerFixture](app, security.PermissionsBinding)
	if err != nil {
		t.Fatal(err)
	}
	fixture.grants = grants
}

func transferActor(t *testing.T) context.Context {
	t.Helper()
	return scope.WithActor(t.Context(), scope.Actor{ID: 41, Kind: scope.User})
}
