package providers

import (
	"context"
	"errors"
	"fmt"
	"github.com/goravel/framework/contracts/binding"
	contractsconfig "github.com/goravel/framework/contracts/config"
	contractsfilesystem "github.com/goravel/framework/contracts/filesystem"
	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/contracts/route"
	coreauthz "github.com/gorazana/core/authz"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	corefilesystem "github.com/gorazana/core/filesystem"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/i18n"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/observe"
	tenancyconfig "github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/database/repositories"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/http/middleware"
	"github.com/gorazana/tenancy/usecases"
	"github.com/gorazana/tenancy/workspace"
	"io/fs"
	"reflect"
	"strings"
	"time"
)

const (
	ManagerBinding            = "tenancy.manager"
	ControllerBinding         = "tenancy.controller"
	AdministrationBinding     = "tenancy.administration"
	LandlordControllerBinding = "tenancy.landlord_controller"
	ManageBinding             = "tenancy.manage"
	TransferBinding           = "tenancy.transfer"
	ResolveBinding            = "tenancy.resolve"
	DatabasesBinding          = "tenancy.databases"
	PermissionsBinding        = "tenancy.permissions"
)

// resolverTimeout bounds one landlord lookup of a tenant database by
// connection name, run on a context detached from any request.
const resolverTimeout = 5 * time.Second

type TenancyProvider struct {
	Permissions []security.Permission
	Routes      []func(route.Router)
	// Catalogue holds resources/lang/<locale>.json, registered as "tenancy".
	Catalogue fs.FS
}

func (*TenancyProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings:     []string{AdministrationBinding, LandlordControllerBinding, SelfProfileControllerBinding, corecontracts.TenantDatabaseProviderBinding, ManagerBinding, contracts.RepositoryBinding, contracts.StorageBinding, contracts.LocksBinding, ManageBinding, TransferBinding, ResolveBinding, DatabasesBinding, PermissionsBinding, ControllerBinding, corecontracts.WorkspaceTenantsBinding, corecontracts.TenantDirectoryBinding, corecontracts.TenantIdentitiesBinding},
		Dependencies: []string{binding.Config, binding.Orm, binding.Schema, binding.Auth, binding.Session, binding.Gate, binding.Log, binding.View, binding.Route, corecontracts.WorkspaceRegistryBinding, corecontracts.LandlordAccountsBinding, corecontracts.TenantAccountsBinding, corecontracts.CurrentIdentityBinding, corecontracts.PermissionCheckerBinding},
	}
}
func (*TenancyProvider) Configure(cfg contractsconfig.Config) error {
	tenancyconfig.Register(cfg)
	return nil
}

func (p *TenancyProvider) Register(app foundation.Application) {
	registrar := module.For(app, "tenancy")
	security.Declarations.Add(registrar, p.Permissions...)
	pipeline.Middleware.Add(registrar, pipeline.Stage{When: pipeline.BeforeSession, Handler: middleware.DomainsFor(func() (string, uint) { return tenancyconfig.OrganisationMode(), tenancyconfig.DefaultOrganisation() })})
	pipeline.BodyLimits.Add(registrar, pipeline.BodyLimit{Route: "POST /admin/tenants/*/logo", Bytes: 3 << 20}, pipeline.BodyLimit{Route: "POST /settings/logo", Bytes: 3 << 20})
	observe.SensitiveKeys.Add(registrar, middleware.LogContextKeys()...)

	registerHelp()
	for _, operation := range apiOperations() {
		pipeline.RouteRules.Add(registrar, operation.rule)
	}
	i18n.Catalogues.Add(registrar, i18n.Catalogue{Namespace: "tenancy", Files: p.Catalogue})
	p.registerLifecycle(app)
	registerSelfProfile(app)
	app.Singleton(ManagerBinding, func(app foundation.Application) (any, error) {
		migrations, err := module.Current().TenantMigrationList()
		if err != nil {
			return nil, err
		}
		manager, err := storage.NewManager(coredatabase.SafeOrm(app.MakeOrm()), app.MakeSchema(), app.MakeConfig(), migrations)
		if err != nil {
			return nil, err
		}
		landlord, err := module.Current().LandlordTableList()
		if err != nil {
			return nil, err
		}
		if err := manager.DeclareLandlord(landlord...); err != nil {
			return nil, err
		}
		// Removed modules' retained tables stay known (core/module
		// RetiredTables): tenant ones are carried as stored, and landlord
		// ones are never mistaken for unregistered tenant data.
		retiredTenant, err := module.Current().RetiredTenantTables()
		if err != nil {
			return nil, err
		}
		if err := manager.DeclareRetired(retiredTenant...); err != nil {
			return nil, err
		}
		purged, err := module.Current().PurgedTenantTables()
		if err != nil {
			return nil, err
		}
		if err := manager.DeclarePurged(purged...); err != nil {
			return nil, err
		}
		retiredLandlord, err := module.Current().RetiredLandlordTables()
		if err != nil {
			return nil, err
		}
		if err := manager.DeclareLandlord(retiredLandlord...); err != nil {
			return nil, err
		}
		// Isolated tenant databases are created at runtime; their connection
		// profiles are registered from the landlord registry on first use,
		// serialised with every profile read (core/database/connections.go).
		// The manager runs it once per build, for every caller waiting on
		// that build, so it is bounded by its own deadline rather than any
		// one caller's context (PERF-F15d).
		manager.SetResolver(func(ctx context.Context, name string) (bool, error) {
			databases, err := makeService[*usecases.Databases](app, DatabasesBinding)
			if err != nil {
				return false, err
			}
			ctx, cancel := context.WithTimeout(ctx, resolverTimeout)
			defer cancel()
			return databases.Lookup(ctx, name)
		})
		return manager, nil
	})
	app.Singleton(DatabasesBinding, func(app foundation.Application) (any, error) {
		repo, manager, _, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		registry, ok := repo.(contracts.DatabaseRegistry)
		usage, used := repo.(contracts.DatabaseUsage)
		if !ok || !used {
			return nil, errors.New("tenancy repository cannot record tenant databases")
		}
		transfer, err := makeService[*usecases.Transfer](app, TransferBinding)
		if err != nil {
			return nil, err
		}
		// The main server holds the shared database; extra PostgreSQL servers
		// come from tenancy configuration.
		servers := []domain.DatabaseServer{{Key: domain.MainServer, Label: "Main server", Connection: manager.SharedConnection()}}
		if configured, ok := app.MakeConfig().Get("tenancy.servers").([]map[string]string); ok {
			for _, server := range configured {
				servers = append(servers, domain.DatabaseServer{Key: server["key"], Label: server["label"], Connection: server["connection"]})
			}
		}
		byKey := map[string]domain.DatabaseServer{}
		for _, server := range servers {
			byKey[server.Key] = server
		}
		provisioner := &storage.Provisioner{Manager: manager, Config: app.MakeConfig(), Directory: app.MakeConfig().GetString("tenancy.database_directory"), Servers: byKey}
		var configured []string
		for _, name := range coredatabase.ConnectionNames(app.MakeConfig()) {
			if !strings.HasPrefix(name, "tdb_") && !strings.HasPrefix(name, "tsrv_") {
				configured = append(configured, name)
			}
		}
		databases := usecases.NewDatabases(registry, provisioner, usage, repo, transfer, configured, manager.SharedConnection())
		databases.Warn = app.MakeLog().Warningf
		tiers, _ := repo.(contracts.TierServers)
		databases.SetServers(servers, tiers)
		return databases, nil
	})
	app.Singleton(corecontracts.TenantDatabaseProviderBinding, func(app foundation.Application) (any, error) { return app.Make(ManagerBinding) })
	app.Singleton(AdministrationBinding, func(app foundation.Application) (any, error) {
		repo, _, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		manage, err := makeService[*usecases.Manage](app, ManageBinding)
		if err != nil {
			return nil, err
		}
		admin := usecases.NewAdministration(repo.(contracts.AdministrationRepository), manage, locks)
		admin.Recorder = auditRecorder()
		if profiles, ok := repo.(contracts.ProfileRepository); ok {
			admin.SetProfiles(profiles, storage.LogoFiles{Disk: func() contractsfilesystem.Driver {
				return corefilesystem.Disk(facades.Config().GetString("tenancy.logo_disk", "local"))
			}})
		}
		return admin, nil
	})
	app.Singleton(LandlordControllerBinding, newLandlordController)
	app.Singleton(contracts.StorageBinding, func(app foundation.Application) (any, error) { return app.Make(ManagerBinding) })
	app.Singleton(contracts.LocksBinding, func(app foundation.Application) (any, error) {
		cfg := app.MakeConfig()
		return storage.NewLocks(coredatabase.SafeOrm(app.MakeOrm()), cfg.GetString("tenancy.lock_directory"), storage.LockLimitsFrom(cfg))
	})
	app.Singleton(contracts.RepositoryBinding, func(app foundation.Application) (any, error) {
		manager, err := makeService[*storage.Manager](app, ManagerBinding)
		if err != nil {
			return nil, err
		}
		accounts, err := makeService[corecontracts.LandlordAccountDirectory](app, corecontracts.LandlordAccountsBinding)
		if err != nil {
			return nil, err
		}
		return repositories.NewTenants(coredatabase.SafeOrm(app.MakeOrm()), manager.SharedConnection(), accounts)
	})
	app.Singleton(ManageBinding, func(app foundation.Application) (any, error) {
		repo, storage, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		manage := usecases.NewManage(repo, storage, locks)
		manage.SingleDeployment = app.MakeConfig().GetString("tenancy.organisation_mode", "multi") != "multi"
		manage.Recorder = auditRecorder()
		permissions, err := makeService[*usecases.Permissions](app, PermissionsBinding)
		if err != nil {
			return nil, err
		}
		manage.SetPermissions(permissions)
		resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
		if err != nil {
			return nil, err
		}
		manage.SetHostAdded(resolve.ForgetHost)
		return manage, nil
	})
	// Every registered tenant permission catalogue is installed through the
	// optional core installer port; without one nothing is installed.
	app.Singleton(PermissionsBinding, func(app foundation.Application) (any, error) {
		repo, _, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		installer, err := makeService[corecontracts.TenantPermissionInstaller](app, corecontracts.TenantPermissionsBinding)
		if err != nil {
			installer = nil
		}
		return usecases.NewPermissions(repo, locks, installer), nil
	})
	app.Singleton(TransferBinding, func(app foundation.Application) (any, error) {
		repo, storage, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		transfer := usecases.NewTransfer(repo, storage, locks)
		transfer.Recorder = auditRecorder()
		return transfer, nil
	})
	app.Singleton(ResolveBinding, func(app foundation.Application) (any, error) {
		repo, _, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		resolve := usecases.NewResolve(repo, locks)
		// Unknown hosts are remembered briefly (PERF-F15d); a domain added
		// in this process clears its entry through Manage.
		resolve.SetHostMisses(usecases.NewHostMisses(usecases.HostMissTTLFrom(app.MakeConfig())))
		return resolve, nil
	})
	app.Singleton(ControllerBinding, newController)
	// The core workspace shell's tenant switcher reads memberships through this adapter.
	app.Singleton(corecontracts.WorkspaceTenantsBinding, func(app foundation.Application) (any, error) {
		manage, err := makeService[*usecases.Manage](app, ManageBinding)
		if err != nil {
			return nil, err
		}
		resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
		if err != nil {
			return nil, err
		}
		tenants := workspace.NewTenants(manage, resolve, publicOriginConfig(app))
		tenants.Single = app.MakeConfig().GetString("tenancy.organisation_mode", "multi") != "multi"
		return tenants, nil
	})
	// Landlord features (Support) name tenants and reach their domains.
	app.Singleton(corecontracts.TenantDirectoryBinding, func(app foundation.Application) (any, error) {
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return nil, err
		}
		return workspace.NewDirectory(admin), nil
	})
	// Public and sign-in pages on a tenant host name its tenant (W4-AUTH).
	app.Singleton(corecontracts.TenantIdentitiesBinding, func(app foundation.Application) (any, error) {
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return nil, err
		}
		return workspace.NewIdentities(admin), nil
	})
}
func (p *TenancyProvider) Boot(app foundation.Application) {
	checker, err := makeService[corecontracts.PermissionChecker](app, corecontracts.PermissionCheckerBinding)
	if err != nil {
		panic(err)
	}
	// Every Tenancy permission is a landlord grant.
	if err := coreauthz.RegisterPermissions(app, app.MakeGate(), "tenancy", p.Permissions, corehttp.LandlordUserID, checker, app.MakeLog()); err != nil {
		panic(err)
	}
	registry, err := makeService[corecontracts.WorkspaceRegistry](app, corecontracts.WorkspaceRegistryBinding)
	if err != nil {
		panic(err)
	}
	if app.MakeConfig().GetString("tenancy.organisation_mode", "multi") == "multi" {
		if err = registry.Register(corecontracts.WorkspaceApp{Key: controllers.WorkspaceKey, Name: "tenancy.app_name", Icon: "tenants", Group: "platform", Tone: "secondary", Order: 5,
			Description: "tenancy.app_description",
			Sections: []corecontracts.WorkspaceSection{
				{Key: "tenants", Label: "tenancy.tenants", Glyph: "tenant", Href: "/admin/tenants", Ability: "tenancy.tenants.view"},
				{Key: "tiers", Label: "tenancy.tiers_and_plans", Glyph: "tier", Href: "/admin/tiers", Ability: "tenancy.tiers.view"},
			}}); err != nil {
			panic(err)
		}
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			panic(err)
		}
		registry.AddInsights("tenancy.tenants.view", workspace.NewTenantInsights(admin, corehttp.Text))
	}
	if err := bootSelfProfile(app, checker, registry); err != nil {
		panic(err)
	}
}

// BindingTypeError reports a composition mismatch without exposing the bound value.
type BindingTypeError struct {
	Binding  string
	Expected string
	Actual   string
}

func (e *BindingTypeError) Error() string {
	return fmt.Sprintf("tenancy binding %q: expected %s, got %s", e.Binding, e.Expected, e.Actual)
}

func makeService[T any](app foundation.Application, key string) (T, error) {
	var zero T
	value, err := app.Make(key)
	if err != nil {
		return zero, err
	}
	service, ok := value.(T)
	if ok {
		reflected := reflect.ValueOf(service)
		switch reflected.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			ok = !reflected.IsNil()
		}
	}
	if !ok {
		return zero, &BindingTypeError{Binding: key, Expected: reflect.TypeFor[T]().String(), Actual: fmt.Sprintf("%T", value)}
	}
	return service, nil
}
func dependencies(app foundation.Application) (contracts.Repository, *storage.Manager, *storage.Locks, error) {
	repo, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
	if err != nil {
		return nil, nil, nil, err
	}
	manager, err := makeService[*storage.Manager](app, ManagerBinding)
	if err != nil {
		return nil, nil, nil, err
	}
	locks, err := makeService[*storage.Locks](app, contracts.LocksBinding)
	return repo, manager, locks, err
}
func newController(app foundation.Application) (any, error) {
	manage, err := makeService[*usecases.Manage](app, ManageBinding)
	if err != nil {
		return nil, err
	}
	resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
	if err != nil {
		return nil, err
	}
	transfer, err := makeService[*usecases.Transfer](app, TransferBinding)
	if err != nil {
		return nil, err
	}
	repo, manager, locks, err := dependencies(app)
	if err != nil {
		return nil, err
	}
	landlord := middleware.LandlordHosts(app.MakeConfig().Get("tenancy.landlord_domains").([]string))
	controller := controllers.NewController(manage, resolve, transfer, recordedMigrate(usecases.NewMigrate(repo, manager, locks)), landlord)
	databases, err := makeService[*usecases.Databases](app, DatabasesBinding)
	if err != nil {
		return nil, err
	}
	controller.SetDatabases(databases)
	return controller, nil
}

func newLandlordController(app foundation.Application) (any, error) {
	admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
	if err != nil {
		return nil, err
	}
	manage, err := makeService[*usecases.Manage](app, ManageBinding)
	if err != nil {
		return nil, err
	}
	transfer, err := makeService[*usecases.Transfer](app, TransferBinding)
	if err != nil {
		return nil, err
	}
	repo, manager, locks, err := dependencies(app)
	if err != nil {
		return nil, err
	}
	names := coredatabase.ConnectionNames(app.MakeConfig())
	landlord := middleware.LandlordHosts(app.MakeConfig().Get("tenancy.landlord_domains").([]string))
	controller := controllers.NewLandlordController(admin, manage, transfer, recordedMigrate(usecases.NewMigrate(repo, manager, locks)), names, manager.SharedConnection(), landlord)
	accounts, err := makeService[corecontracts.TenantAccounts](app, corecontracts.TenantAccountsBinding)
	if err != nil {
		return nil, err
	}
	provision := usecases.NewProvisionOwner(repo, manager, locks, accounts)
	permissions, err := makeService[*usecases.Permissions](app, PermissionsBinding)
	if err != nil {
		return nil, err
	}
	provision.SetPermissions(permissions)
	controller.SetOwnerProvisioner(provision)
	databases, err := makeService[*usecases.Databases](app, DatabasesBinding)
	if err != nil {
		return nil, err
	}
	controller.SetDatabases(databases)
	// Optional: with a Jobs module, moves run in the background; without
	// one they run within the request, bounded to ten minutes.
	if app.MakeConfig().GetBool("tenancy.background_transfers", true) {
		if jobs, err := makeService[corecontracts.JobDispatcher](app, corecontracts.JobDispatcherBinding); err == nil {
			controller.SetJobs(jobs)
		}
	}
	return controller, nil
}

// auditWriter records through the Audit module when it is installed.
type auditWriter struct{}

func (auditWriter) Record(ctx context.Context, event corecontracts.AuditEvent) error {
	writer, err := facades.Resolve[corecontracts.AuditWriter](corecontracts.AuditWriterBinding)
	if err != nil {
		// Audit is optional, as with corehttp.Audit.
		return nil
	}
	return writer.Record(ctx, event)
}

func recordedMigrate(migrate *usecases.Migrate) *usecases.Migrate {
	migrate.Recorder = auditRecorder()
	return migrate
}

// auditRecorder reports append failures through the safe logging boundary,
// never through Audit itself. Neither the raw error nor event data reaches logs.
func auditRecorder() usecases.Recorder {
	return usecases.Recorder{
		Writer: auditWriter{},
		ReportFailure: func(ctx context.Context) {
			corehttp.Log(ctx).Error("Tenancy audit append failed")
		},
	}
}
