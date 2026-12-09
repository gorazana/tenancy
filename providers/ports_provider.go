package providers

import (
	"context"

	"github.com/goravel/framework/contracts/binding"
	"github.com/goravel/framework/contracts/foundation"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
	corehttp "github.com/gorazana/core/http"

	tenancyconfig "github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/usecases"
)

// TenancyStoresProvider binds core's tenancy.stores port and nothing else
// (ADR-21, ADR-23 R45, R49): where each tenant's scoped rows live.
type TenancyStoresProvider struct{}

func (*TenancyStoresProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings:     []string{coretenancy.StoresBinding},
		Dependencies: []string{contracts.RepositoryBinding, ManagerBinding},
	}
}

func (*TenancyStoresProvider) Register(app foundation.Application) {
	app.Singleton(coretenancy.StoresBinding, func(app foundation.Application) (any, error) {
		tenants, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
		if err != nil {
			return nil, err
		}
		manager, err := makeService[*storage.Manager](app, ManagerBinding)
		if err != nil {
			return nil, err
		}
		return usecases.NewStores(tenants, manager), nil
	})
}

func (*TenancyStoresProvider) Boot(foundation.Application) {}

// TenancyTenantsProvider binds core's tenancy.tenants port and nothing else
// (ADR-21, ADR-23 R45, R49): the pipeline's core.tenant stage, jobs and
// commands resolve and enter tenants through it.
type TenancyTenantsProvider struct{}

func (*TenancyTenantsProvider) Relationship() binding.Relationship {
	return binding.Relationship{
		Bindings:     []string{coretenancy.TenantsBinding},
		Dependencies: []string{ResolveBinding, contracts.RepositoryBinding, binding.Config},
	}
}

func (*TenancyTenantsProvider) Register(app foundation.Application) {
	app.Singleton(coretenancy.TenantsBinding, func(app foundation.Application) (any, error) { return newTenants(app) })
}

func (*TenancyTenantsProvider) Boot(foundation.Application) {}

// newTenants builds the tenancy.tenants implementation from the
// deployment configuration: the installation hosts, the organisation mode
// and the persisted single-deployment selection.
func newTenants(app foundation.Application) (*usecases.Tenants, error) {
	resolve, err := makeService[*usecases.Resolve](app, ResolveBinding)
	if err != nil {
		return nil, err
	}
	repo, err := makeService[contracts.Repository](app, contracts.RepositoryBinding)
	if err != nil {
		return nil, err
	}
	cfg := app.MakeConfig()
	installation, _ := cfg.Get("tenancy.landlord_domains").([]string)
	tenants := usecases.NewTenants(resolve, repo, installation, func() string { return cfg.GetString("tenancy.organisation_mode", usecases.ModeMulti) }, tenancyconfig.SingleSelection)
	tenants.Recorder = auditRecorder()
	tenants.Warn = func(ctx context.Context, format string, args ...any) { corehttp.Log(ctx).Warningf(format, args...) }
	return tenants, nil
}
