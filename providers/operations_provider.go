package providers

import (
	"context"
	"os"
	"strings"

	corecontracts "github.com/gorazana/core/contracts"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	tenancyconfig "github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/usecases"

	"github.com/goravel/framework/contracts/binding"
	contractsconfig "github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/foundation"
)

// TenancyOperationsProvider binds the core TenantOperations port so other
// modules' jobs and commands can enter a tenant without importing tenancy,
// and TenantLicensing so a commercial module can move licence windows.
type TenancyOperationsProvider struct{}

func (*TenancyOperationsProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings:     []string{corecontracts.TenantRestoresBinding, corecontracts.TenantSnapshotsBinding, coretenancy.StorePurgesBinding, corecontracts.TenantOperationsBinding, corecontracts.TenantLicensingBinding, corecontracts.TenantURLsBinding, corecontracts.PlatformSiteTenantsBinding},
		Dependencies: []string{ResolveBinding, contracts.RepositoryBinding, AdministrationBinding, binding.Config},
	}
}

func (*TenancyOperationsProvider) Register(app foundation.Application) {
	app.Singleton(corecontracts.TenantRestoresBinding, func(app foundation.Application) (any, error) {
		repo, manager, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		return usecases.Restores{Tenants: repo, Metadata: repo.(contracts.RestoreMetadata), Claims: repo.(contracts.RestoreClaims), Storage: manager, Locks: locks, SingleDeployment: tenancyconfig.OrganisationMode() != "multi", DefaultOrganisation: tenancyconfig.DefaultOrganisation()}, nil
	})
	app.Singleton(corecontracts.TenantSnapshotsBinding, func(app foundation.Application) (any, error) {
		repo, manager, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		return usecases.Snapshots{Tenants: repo, Locks: locks, Storage: manager}, nil
	})
	// module:purge removes a module's organisation data through this port.
	app.Singleton(coretenancy.StorePurgesBinding, func(app foundation.Application) (any, error) {
		repo, manager, locks, err := dependencies(app)
		if err != nil {
			return nil, err
		}
		purges := usecases.Purges{Tenants: repo, Locks: locks, Storage: manager}
		// Stores no organisation uses now can still hold a module's tables.
		if registry, ok := repo.(contracts.DatabaseRegistry); ok {
			purges.Recorded = func(ctx context.Context) ([]string, error) {
				databases, err := registry.Databases(ctx)
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(databases))
				for _, database := range databases {
					names = append(names, database.Connection)
				}
				return names, nil
			}
		}
		cfg := app.MakeConfig()
		purges.Configured = func() []string {
			return staticTenantStores(cfg, manager.SharedConnection(), func(name string) bool {
				info, err := os.Stat(name)
				return err == nil && info.Mode().IsRegular()
			})
		}
		return purges, nil
	})
	app.Singleton(corecontracts.TenantURLsBinding, func(app foundation.Application) (any, error) {
		tenants, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
		if err != nil {
			return nil, err
		}
		metadata, ok := tenants.(contracts.AdministrationRepository)
		if !ok {
			return nil, corecontracts.ErrTenantUnavailable
		}
		return usecases.NewURLs(metadata, publicOriginConfig(app)), nil
	})
	app.Singleton(corecontracts.TenantOperationsBinding, func(app foundation.Application) (any, error) {
		resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
		if err != nil {
			return nil, err
		}
		tenants, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
		if err != nil {
			return nil, err
		}
		return usecases.NewOperations(resolve, tenants), nil
	})
	app.Singleton(corecontracts.PlatformSiteTenantsBinding, func(app foundation.Application) (any, error) {
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return nil, err
		}
		tenants, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
		if err != nil {
			return nil, err
		}
		purposes, ok := tenants.(contracts.PurposeTenants)
		if !ok {
			return nil, corecontracts.ErrTenantUnavailable
		}
		resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
		if err != nil {
			return nil, err
		}
		return usecases.NewPlatformSite(admin, purposes, usecases.NewOperations(resolve, tenants)), nil
	})
	app.Singleton(corecontracts.TenantLicensingBinding, func(app foundation.Application) (any, error) {
		admin, err := makeService[*usecases.Administration](app, AdministrationBinding)
		if err != nil {
			return nil, err
		}
		return usecases.Licensing{Admin: admin}, nil
	})
}

func (*TenancyOperationsProvider) Boot(foundation.Application) {}

// staticTenantStores lists the configured profiles that can hold tenant
// tables besides the shared store: static profiles (not tdb_ databases or
// tsrv_ servers) on the shared store's engine, since an organisation only
// ever moves within one engine, so the other engine's stock profile is
// never a candidate. The landlord's default profile is one when it is not
// the shared store: with TENANT_SHARED_CONNECTION set to another profile,
// Tenancy accepts the default as a move destination, so it can hold tables
// organisations left behind. It is only read unless it holds them. A SQLite
// profile counts only when its file exists: opening a missing one would
// create it.
func staticTenantStores(cfg contractsconfig.Config, shared string, exists func(string) bool) []string {
	// Profiles name their engine as diagnostic_driver ("sqlite", "postgres");
	// their driver itself is a constructor ("via"), not a string.
	const key = "diagnostic_driver"
	engine := coredatabase.ConnectionString(cfg, shared, key)
	var out []string
	for _, name := range coredatabase.ConnectionNames(cfg) {
		if name == shared || strings.HasPrefix(name, "tdb_") || strings.HasPrefix(name, "tsrv_") {
			continue
		}
		if engine == "" || coredatabase.ConnectionString(cfg, name, key) != engine {
			continue
		}
		if engine == "sqlite" && !exists(coredatabase.ConnectionString(cfg, name, "database")) {
			continue
		}
		out = append(out, name)
	}
	return out
}
