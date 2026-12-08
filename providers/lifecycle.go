package providers

import (
	"github.com/goravel/framework/contracts/foundation"
	coreauthz "github.com/gorazana/core/authz"
	coreconsole "github.com/gorazana/core/console"
	"github.com/gorazana/core/contracts/audit"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/http/pipeline"
	"github.com/gorazana/core/jobs"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/console"
	migrations "github.com/gorazana/tenancy/database/migrations/landlord"
	scopedmigrations "github.com/gorazana/tenancy/database/migrations/scoped"
	"github.com/gorazana/tenancy/usecases"
)

func (p *TenancyProvider) registerLifecycle(app foundation.Application) {
	registrar := module.For(app, "tenancy")
	coredatabase.Migrations.Add(registrar, &migrations.CreateLandlordTenancyTables{}, &migrations.AddLandlordAdministrationMetadata{}, &migrations.CreateTenantProfiles{}, &migrations.CreateTenantDatabases{}, &migrations.AddTenantDatabaseServers{}, &migrations.AddTenantPrimaryDomains{}, &migrations.CreateTenantRestoreClaims{}, &migrations.AddTenantPurpose{}, &migrations.DetachLandlordAccounts{}, &migrations.RenameProfileWorkspace{})
	coredatabase.ScopedMigrations.Add(registrar, coredatabase.ScopedMigration{Signature: "20261205000100_rename_member_profile_workspace", Up: scopedmigrations.RenameProfileWorkspace},
		coredatabase.ScopedMigration{Signature: "20261208000000_drop_tenant_migrations", Up: scopedmigrations.DropTenantMigrations})
	coreconsole.Commands.Add(registrar, &console.Migrate{}, &console.Transfer{}, &console.Databases{}, &console.Create{}, &console.Permissions{})
	pipeline.Routes.Add(registrar, p.Routes...)
	audit.Types.Add(registrar, usecases.AuditTypes...)
	// Database moves run as background jobs when a Jobs module is present
	// (PERF-003): they outlive the request deadline and survive restarts.
	// The job re-checks its actor through core authz (ADR-23 R59.7.4).
	jobs.Jobs.Add(registrar, transferJob(app, coreauthz.Allows))
}
