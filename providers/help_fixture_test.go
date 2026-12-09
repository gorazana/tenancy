package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	frameworkaccess "github.com/goravel/framework/auth/access"
	contractsaccess "github.com/goravel/framework/contracts/auth/access"
	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"
	contractshttp "github.com/goravel/framework/contracts/http"
	contractslog "github.com/goravel/framework/contracts/log"
	"github.com/goravel/framework/contracts/route"
	framework "github.com/goravel/framework/foundation"

	"github.com/gorazana/core/authz"
	"github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/database"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/kernel/subject"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/testing/fakes"
	"github.com/gorazana/core/ui"
	"github.com/gorazana/core/workspace"
	"github.com/gorazana/core/workspace/domain"
	corecontrollers "github.com/gorazana/core/workspace/http/controllers"
	"github.com/gorazana/core/workspace/usecases"
)

type helpRouter struct {
	route.Route
	infos []contractshttp.Info
}

func (r *helpRouter) GetRoutes() []contractshttp.Info { return r.infos }

type helpFixture struct {
	app      foundation.Application
	registry *module.Registry
}

func newHelpFixture(t *testing.T) helpFixture {
	t.Helper()
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	app := fakes.App(t)
	core := module.New([]byte(`{"schema":2,"key":"core","package":"github.com/gorazana/core","version":"` + module.CoreVersion + `","core":"^` + module.CoreVersion + `","title":"Core","summary":"Help fixture"}`))
	owner := module.New([]byte(`{"schema":2,"key":"tenancy","package":"example.test/tenancy","version":"1.0.0","core":"^` + module.CoreVersion + `","title":"tenancy","summary":"Help fixture"}`))
	// The workspace shell uses Access's existing sign-in destination when
	// rejecting an anonymous request. It is not a Tenancy-owned route.
	access := module.New([]byte(`{"schema":2,"key":"access","package":"example.test/access","version":"1.0.0","core":"^` + module.CoreVersion + `","title":"Access","summary":"Sign-in fixture"}`))
	registry := module.NewRegistry(core, owner, access)
	module.Bind(app, registry)
	registry.Providers(app.MakeConfig())
	if err := registry.Err(); err != nil {
		t.Fatal(err)
	}
	registerHelp(app)
	security.Declarations.Add(module.For(app, "tenancy"), helpPermissions...)
	security.Declarations.Add(module.For(app, "tenancy"), selfProfilePermissions...)

	router := &helpRouter{}
	app.Instance(binding.Route, router)
	ui.RouteKeys.Add(module.For(app, "access"), ui.RouteKey{Key: "auth.login", Route: "access.login.show"})
	pipeline.Routes.Add(module.For(app, "access"), func(route.Router) {
		router.infos = append(router.infos, contractshttp.Info{Method: "GET|HEAD", Name: "access.login.show", Path: "/login"})
	})
	pipeline.Routes.Add(module.For(app, "tenancy"), func(route.Router) {
		// These are the existing browser endpoints in routes/web.go and routes/self_profile.go.
		router.infos = append(router.infos,
			contractshttp.Info{Method: "GET|HEAD", Name: "tenancy.tenants.create", Path: "/admin/tenants/create"},
			contractshttp.Info{Method: "GET|HEAD", Name: "tenancy.tenants.index", Path: "/admin/tenants"},
			contractshttp.Info{Method: "GET|HEAD", Name: "tenancy.tiers.index", Path: "/admin/tiers"},
			contractshttp.Info{Method: "GET|HEAD", Name: "tenancy.profile.show", Path: "/settings/profile"},
		)
	})
	for _, register := range pipeline.Routes.All(registry) {
		register(router)
	}
	if err := registry.Finalize(); err != nil {
		t.Fatal(err)
	}
	return helpFixture{app: app, registry: registry}
}

// helpPermissions are the platform pages' permissions the fixture declares.
var helpPermissions = []security.Permission{
	{Name: "tenancy.tenants.create", Available: security.InstallationOnly},
	{Name: "tenancy.tenants.view", Available: security.InstallationOnly},
	{Name: "tenancy.tiers.view", Available: security.InstallationOnly},
}

type helpActors struct{ contracts.WorkspaceActors }

func (helpActors) Find(_ context.Context, id uint) (*contracts.WorkspaceActor, error) {
	return &contracts.WorkspaceActor{ID: id, Name: "Reader"}, nil
}

type helpPreferences struct{ contracts.WorkspacePreferences }

func (helpPreferences) Pins(context.Context, uint) ([]string, error) { return nil, nil }
func (helpPreferences) Settings(context.Context, uint) (domain.WorkspaceSettings, error) {
	return domain.DefaultWorkspaceSettings(), nil
}

type helpTranslator struct{ contracts.Translator }

func (helpTranslator) Text(_ context.Context, key string, _ map[string]any) string { return key }

type helpLog struct{ contractslog.Log }

func (l *helpLog) WithContext(context.Context) contractslog.Log { return l }
func (*helpLog) Warningf(string, ...any)                        {}
func (*helpLog) Errorf(string, ...any)                          {}

// Each grant belongs to the trusted tenant and actor in scope, read through
// core's Gate abilities (authz.Register). No detached Help actor or audience
// is constructed.
type helpGrants map[scope.TenantID]map[uint]map[string]bool

// helpSecurity is security.permissions over helpGrants. As a provider's
// realm catalogues do, it holds an installation-only permission only in
// installation scope and a tenant permission only in a tenant.
type helpSecurity struct {
	security.Permissions
	grants helpGrants
}

func (h helpSecurity) Allows(ctx context.Context, permission string, _ ...subject.Ref) (bool, error) {
	current := scope.From(ctx)
	for _, declared := range append(append([]security.Permission(nil), helpPermissions...), selfProfilePermissions...) {
		if declared.Name == permission && (declared.Available == security.InstallationOnly) != (current.Tenant == 0) {
			return false, nil
		}
	}
	return h.grants[current.Tenant][uint(current.Actor.ID)][permission], nil
}

func (f helpFixture) controller(t *testing.T, grants helpGrants, before func(context.Context, string, map[string]any) contractsaccess.Response) *corecontrollers.WorkspaceController {
	t.Helper()
	previous := framework.App
	framework.App = f.app
	t.Cleanup(func() { framework.App = previous })
	f.app.Instance(security.PermissionsBinding, helpSecurity{grants: grants})
	f.app.Instance(contracts.WorkspaceActorsBinding, helpActors{})
	f.app.Instance(contracts.TranslatorBinding, helpTranslator{})
	f.app.Instance(binding.Log, &helpLog{})
	gate := frameworkaccess.NewGate(t.Context())
	if before != nil {
		gate.Before(before)
	}
	f.app.Instance(binding.Gate, gate)
	if err := authz.Register(f.app); err != nil {
		t.Fatal(err)
	}
	workspaceRegistry := workspace.NewRegistry()
	if err := bootSelfProfile(workspaceRegistry); err != nil {
		t.Fatal(err)
	}
	service := usecases.NewWorkspace(workspaceRegistry, helpPreferences{}, nil)
	f.app.Instance(contracts.WorkspaceServiceBinding, service)
	return corecontrollers.NewWorkspaceController(f.app, service)
}

type helpRequest struct{ contractshttp.ContextRequest }

func (helpRequest) Method() string                  { return "GET" }
func (helpRequest) Path() string                    { return "/help" }
func (helpRequest) HasSession() bool                { return false }
func (helpRequest) Cookie(string, ...string) string { return "" }
func (helpRequest) Header(name string, _ ...string) string {
	if name == "Accept" {
		return "application/json"
	}
	return ""
}

type helpContextBase = contractshttp.Context
type helpContext struct {
	helpContextBase
	base     context.Context
	response *helpResponse
}

func (c helpContext) Deadline() (time.Time, bool)             { return c.base.Deadline() }
func (c helpContext) Done() <-chan struct{}                   { return c.base.Done() }
func (c helpContext) Err() error                              { return c.base.Err() }
func (c helpContext) Value(key any) any                       { return c.base.Value(key) }
func (c helpContext) Request() contractshttp.ContextRequest   { return helpRequest{} }
func (c helpContext) Response() contractshttp.ContextResponse { return c.response }

type helpResponse struct {
	contractshttp.ContextResponse
	status  int
	headers map[string]string
	body    []byte
}

type helpReply struct{}

func (helpReply) Render() error { return nil }
func (helpReply) Abort() error  { return nil }
func (r *helpResponse) Header(key, value string) contractshttp.ContextResponse {
	if r.headers == nil {
		r.headers = map[string]string{}
	}
	r.headers[key] = value
	return r
}
func (r *helpResponse) Json(status int, body any) contractshttp.AbortableResponse {
	r.status = status
	r.body, _ = json.Marshal(body)
	return helpReply{}
}
func (r *helpResponse) Status(status int) contractshttp.ResponseStatus {
	r.status = status
	return helpStatus{response: r}
}

type helpStatus struct {
	contractshttp.ResponseStatus
	response *helpResponse
}

func (s helpStatus) String(format string, args ...any) contractshttp.AbortableResponse {
	s.response.body = []byte(fmt.Sprintf(format, args...))
	return helpReply{}
}

func helpContextFor(t *testing.T, tenant scope.TenantID, actor uint) context.Context {
	t.Helper()
	return scope.WithActor(scope.WithTenant(t.Context(), tenant), scope.Actor{ID: scope.ActorID(actor), Kind: scope.User})
}

func requestHelp(controller *corecontrollers.WorkspaceController, ctx context.Context) *helpResponse {
	ctx, _ = database.WithRequestFailures(ctx)
	response := &helpResponse{}
	controller.Help(helpContext{base: ctx, response: response})
	return response
}

func (r *helpResponse) keys(t *testing.T) []string {
	t.Helper()
	if r.status != 200 {
		t.Fatalf("Help returned %d: %s", r.status, r.body)
	}
	var props corehttp.WorkspaceHelpProps
	if err := json.Unmarshal(r.body, &props); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(props.Items))
	for _, item := range props.Items {
		keys = append(keys, item.Key)
	}
	return keys
}
