package tenancymodule

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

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
	cfg := facades.Config()
	placement, err := tenancyconfig.Resolve(cfg)
	if err != nil {
		return nil, err
	}
	options := storage.RetainedTableOptions{
		Landlord: cfg.GetString("database.default"), Shared: placement.SharedConnection,
		Connections:      map[string]database.Config{},
		ConnectionErrors: map[string]error{},
		Servers:          map[string]string{domain.MainServer: placement.SharedConnection},
	}
	// Configured application profiles keep precedence; generated placement
	// profiles are available only in this diagnostic's in-memory catalogue.
	names := coredatabase.ConnectionNames(cfg)
	configured := map[string]bool{}
	for _, name := range names {
		configured[name] = true
	}
	for name := range placement.Connections {
		if !configured[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if !diagnosticConnectionName.MatchString(name) {
			options.ConnectionErrors[name] = errors.New("database configuration has an invalid connection name")
			continue
		}
		var profile map[string]any
		var ok bool
		var source config.Config = cfg
		if configured[name] {
			profile, ok = coredatabase.ConnectionProfile(cfg, name)
		} else {
			profile, ok = placement.Connections[name]
			source = diagnosticProfile{Config: cfg, prefix: "database.connections." + name + ".", values: profile}
		}
		if !ok {
			options.ConnectionErrors[name] = errors.New("connection has no diagnostic configuration profile")
			continue
		}
		engine, _ := profile["diagnostic_driver"].(string)
		if engine != "sqlite" && engine != "postgres" {
			options.ConnectionErrors[name] = errors.New("connection requires diagnostic_driver set to sqlite or postgres")
			continue
		}
		metadata, err := diagnosticWriter(source, name, engine)
		if err != nil {
			options.ConnectionErrors[name] = err
			continue
		}
		options.Connections[name] = metadata
	}
	for _, server := range placement.Servers {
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

// diagnosticProfile gives the pinned driver its resolved, read-only profile
// while retaining framework settings such as app.timezone. It is never used
// for runtime configuration or provider registration.
type diagnosticProfile struct {
	config.Config
	prefix string
	values map[string]any
}

func (p diagnosticProfile) Get(key string, defaults ...any) any {
	if field, ok := strings.CutPrefix(key, p.prefix); ok {
		if value, found := p.values[field]; found {
			return value
		}
		if len(defaults) > 0 {
			return defaults[0]
		}
		return nil
	}
	return p.Config.Get(key, defaults...)
}

func (p diagnosticProfile) GetString(key string, defaults ...string) string {
	if !strings.HasPrefix(key, p.prefix) {
		return p.Config.GetString(key, defaults...)
	}
	if v := p.Get(key); v != nil {
		return fmt.Sprint(v)
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return ""
}

func (p diagnosticProfile) GetInt(key string, defaults ...int) int {
	if !strings.HasPrefix(key, p.prefix) {
		return p.Config.GetInt(key, defaults...)
	}
	if n, err := strconv.Atoi(p.GetString(key)); err == nil {
		return n
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return 0
}

func (p diagnosticProfile) GetBool(key string, defaults ...bool) bool {
	if !strings.HasPrefix(key, p.prefix) {
		return p.Config.GetBool(key, defaults...)
	}
	if b, err := strconv.ParseBool(p.GetString(key)); err == nil {
		return b
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return false
}
