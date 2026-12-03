package tenancymodule

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/postgres"
	"github.com/goravel/sqlite"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/module"
	tenancyconfig "github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/domain"
)

// retainedTableInspector constructs a passive diagnostic, independent of boot.
// Runtime configuration is read only when a nonempty inspection is requested.
func retainedTableInspector() (module.StoreInspector, error) {
	return retainedInspector{}, nil
}

type retainedInspector struct{}

func (retainedInspector) InspectTables(ctx context.Context, request module.TableRequest) ([]module.TableObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(request.Installation)+len(request.Scoped)+len(request.ScopedMigrations) == 0 {
		return nil, nil
	}
	inspector, err := configuredRetainedInspector()
	if err != nil {
		return nil, err
	}
	return inspector.InspectTables(ctx, request)
}

// Configuration declares connection metadata in memory. No provider boot,
// runtime driver factory, store creation or data/schema write takes place.
func configuredRetainedInspector() (module.StoreInspector, error) {
	cfg := facades.ConfigFor("tenancy")
	tenancyconfig.Register(cfg)
	options := storage.RetainedTableOptions{
		Landlord: cfg.GetString("database.default"), Shared: cfg.GetString("tenancy.shared_connection"),
		Connections:      map[string]database.Config{},
		ConnectionErrors: map[string]error{},
		Servers:          map[string]string{domain.MainServer: cfg.GetString("tenancy.shared_connection")},
	}
	for _, name := range coredatabase.ConnectionNames(cfg) {
		if !diagnosticConnectionName.MatchString(name) {
			options.ConnectionErrors[name] = errors.New("database configuration has an invalid connection name")
			continue
		}
		profile, ok := coredatabase.ConnectionProfile(cfg, name)
		if !ok {
			options.ConnectionErrors[name] = errors.New("connection has no diagnostic configuration profile")
			continue
		}
		engine, _ := profile["diagnostic_driver"].(string)
		if engine != "sqlite" && engine != "postgres" {
			options.ConnectionErrors[name] = errors.New("connection requires diagnostic_driver set to sqlite or postgres")
			continue
		}
		metadata, err := diagnosticWriter(cfg, name, engine)
		if err != nil {
			options.ConnectionErrors[name] = err
			continue
		}
		options.Connections[name] = metadata
	}
	servers, ok := cfg.Get("tenancy.servers").([]map[string]string)
	if !ok {
		return nil, errors.New("tenant placement-server configuration is invalid")
	}
	for _, server := range servers {
		if server["key"] == "" || !diagnosticConnectionName.MatchString(server["connection"]) {
			return nil, errors.New("tenant placement-server configuration is invalid")
		}
		options.Servers[server["key"]] = server["connection"]
	}
	return storage.NewRetainedTableInspector(options)
}

var diagnosticConnectionName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

func diagnosticWriter(cfg config.Config, name, engine string) (metadata database.Config, err error) {
	// These installed driver constructors and Pool methods only materialize
	// configuration. Using a via closure could resolve services or open stores.
	unlock := coredatabase.LockConnections()
	defer unlock()
	defer func() {
		if recover() != nil {
			metadata = database.Config{}
			err = fmt.Errorf("connection %q metadata could not be materialized", name)
		}
	}()
	var pool database.Pool
	if engine == "sqlite" {
		pool = sqlite.NewSqlite(cfg, nil, name).Pool()
	} else {
		pool = postgres.NewPostgres(cfg, nil, nil, name).Pool()
	}
	if len(pool.Writers) != 1 {
		return database.Config{}, fmt.Errorf("connection %q requires exactly one writer for read-only inspection", name)
	}
	metadata = pool.Writers[0]
	metadata.Dialector = nil
	return metadata, nil
}
