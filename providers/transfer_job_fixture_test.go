package providers

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	frameworkaccess "github.com/goravel/framework/auth/access"
	frameworkconfig "github.com/goravel/framework/config"
	contractsaccess "github.com/goravel/framework/contracts/auth/access"
	"github.com/goravel/framework/contracts/binding"
	contractslog "github.com/goravel/framework/contracts/log"
	"github.com/goravel/framework/foundation"

	"github.com/gorazana/core/authz"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/scope"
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
	tenancy := module.New([]byte(fmt.Sprintf(`{"schema":2,"key":"tenancy","package":"github.com/gorazana/tenancy","version":"0.5.0","core":%q,"title":"Tenancy","summary":"Job fixture"}`, "^"+module.CoreVersion)))
	r := module.NewRegistry(core, tenancy)
	module.Bind(app, r)
	r.Providers(cfg)
	jobs.Jobs.Add(module.For(app, "tenancy"), transferJob(app))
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

func (g *transferGrants) Allows(ctx context.Context, actor uint, permission string) (bool, error) {
	g.calls++
	return g.allow && actor == 41 && scope.From(ctx).Tenant == 0 && permission == "tenancy.databases.transfer", g.err
}

type transferLog struct{ contractslog.Log }

func (l *transferLog) WithContext(context.Context) contractslog.Log { return l }
func (*transferLog) Warningf(string, ...any)                        {}
func (*transferLog) Errorf(string, ...any)                          {}

// This explicit test identity isolates the admitted handler and owner journal.
// The held restored-actor diagnostic uses the installed CurrentIdentity and
// LandlordUserID instead; it does not substitute this test identity.
func allowTransfer(t *testing.T, app *foundation.Application, grants *transferGrants, before func(context.Context, string, map[string]any) contractsaccess.Response) {
	t.Helper()
	gate := frameworkaccess.NewGate(t.Context())
	if before != nil {
		gate.Before(before)
	}
	app.Instance(binding.Gate, gate)
	if err := authz.RegisterPermissions(app, gate, "tenancy", []security.Permission{
		{Name: "tenancy.databases.transfer", Available: security.InstallationOnly},
	}, func(ctx context.Context) (uint, error) { return uint(scope.From(ctx).Actor.ID), nil }, grants, &transferLog{}); err != nil {
		t.Fatal(err)
	}
}

func transferActor(t *testing.T) context.Context {
	t.Helper()
	return scope.WithActor(t.Context(), scope.Actor{ID: 41, Kind: scope.User})
}
