package providers

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/goravel/framework/contracts/foundation"
	coreconsole "github.com/gorazana/core/console"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/audit"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/console"
	migrations "github.com/gorazana/tenancy/database/migrations/landlord"
	"github.com/gorazana/tenancy/database/seeders"
	"github.com/gorazana/tenancy/usecases"
)

func (p *TenancyProvider) registerLifecycle(app foundation.Application) {
	registrar := module.For(app, "tenancy")
	coredatabase.Migrations.Add(registrar, &migrations.CreateLandlordTenancyTables{}, &migrations.AddLandlordAdministrationMetadata{}, &migrations.CreateTenantProfiles{}, &migrations.CreateTenantDatabases{}, &migrations.AddTenantDatabaseServers{}, &migrations.AddTenantPrimaryDomains{}, &migrations.CreateTenantRestoreClaims{}, &migrations.AddTenantPurpose{}, &migrations.DetachLandlordAccounts{})
	coredatabase.Seeders.Add(registrar, coredatabase.Seeder{Seeder: &seeders.PermissionSeeder{Definitions: p.Permissions}})
	coredatabase.Seeders.Add(registrar, coredatabase.Seeder{Seeder: &seeders.DatabaseSeeder{Permissions: p.Permissions}})
	coreconsole.Commands.Add(registrar, &console.Migrate{}, &console.Transfer{}, &console.Databases{}, &console.Create{}, &console.Permissions{})
	pipeline.Routes.Add(registrar, p.Routes...)
	audit.Types.Add(registrar, usecases.AuditTypes...)
	// Database moves run as background jobs when a Jobs module is present
	// (PERF-003): they outlive the request deadline and survive restarts.
	module.JobTypes("tenancy", corecontracts.JobDefinition{Type: usecases.TransferJob, Version: 1, Timeout: 6 * time.Hour, MaxAttempts: 3,
		Backoff: time.Minute, Concurrency: corecontracts.JobConcurrencyType, Ability: "tenancy.databases.transfer",
		Handle: func(ctx context.Context, run corecontracts.JobRun) error {
			var move usecases.TransferPayload
			if err := run.Payload(&move); err != nil {
				return corecontracts.JobPermanent(err)
			}
			databases, err := facades.Resolve[*usecases.Databases](DatabasesBinding)
			if err != nil {
				return err
			}
			_ = run.Stage(ctx, "moving", map[string]string{"tenant": strconv.FormatUint(uint64(move.Tenant), 10)})
			target := move.Connection
			if move.Destination != "" {
				target, err = databases.MoveOnce(ctx, move.Tenant, move.Destination, move.From)
			} else {
				err = databases.ResumeOnce(ctx, move.Tenant, move.Connection)
			}
			if errors.Is(err, usecases.ErrUnknownDestination) {
				return corecontracts.JobPermanent(err)
			}
			if err == nil {
				err = run.Stage(ctx, "moved", map[string]string{"tenant": strconv.FormatUint(uint64(move.Tenant), 10), "connection": target})
			}
			return err
		}})
}
