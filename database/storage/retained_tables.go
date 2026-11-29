package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/goravel/framework/contracts/database"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
)

// RetainedTableOptions contains writer connection metadata only. Construction
// neither opens a store nor resolves a framework service. Dialector fields are
// ignored; the inspector owns separate read-only SQL connections.
type RetainedTableOptions struct {
	Landlord    string
	Shared      string
	Connections map[string]database.Config
	// ConnectionErrors records metadata failures without making unrelated
	// profiles unavailable. A selected error takes precedence over a profile
	// or a provisioned-database fallback. Public diagnostics sanitize its text.
	ConnectionErrors map[string]error
	Servers          map[string]string
	Timeout          time.Duration
}

type RetainedTableInspector struct {
	options RetainedTableOptions
}

var _ corecontracts.RetainedTableInspector = (*RetainedTableInspector)(nil)

func NewRetainedTableInspector(options RetainedTableOptions) (*RetainedTableInspector, error) {
	if !connectionName.MatchString(options.Landlord) {
		return nil, errors.New("retained table inspection requires a valid landlord connection name")
	}
	if options.Timeout <= 0 {
		options.Timeout = 5 * time.Second
	}
	if options.Timeout > 30*time.Second {
		return nil, errors.New("retained table inspection timeout must not exceed 30 seconds per store")
	}
	options.Connections = maps.Clone(options.Connections)
	for name, profile := range options.Connections {
		if profile.Driver == "PostgreSQL" && profile.Schema == "" {
			profile.Schema = "public"
		}
		profile.Dialector = nil
		options.Connections[name] = profile
	}
	options.ConnectionErrors = maps.Clone(options.ConnectionErrors)
	for name, err := range options.ConnectionErrors {
		if err != nil {
			options.ConnectionErrors[name] = &retainedProblem{message: "diagnostic connection configuration is unavailable", cause: err}
		}
	}
	options.Servers = maps.Clone(options.Servers)
	if options.Servers == nil {
		options.Servers = map[string]string{}
	}
	if _, ok := options.Servers[domain.MainServer]; !ok {
		options.Servers[domain.MainServer] = options.Shared
	}
	return &RetainedTableInspector{options: options}, nil
}

type retainedProfile struct {
	config database.Config
	// A recorded isolated database replaces the server profile's database even
	// when that profile uses a DSN. Static DSNs retain their ordinary precedence.
	databaseOverride string
}

type retainedResolved struct {
	profile retainedProfile
	err     error
}

type retainedCatalogue struct {
	tables     map[string]bool
	signatures map[string]bool // tenant_migrations rows, read only when requested
	err        error
}

func (i *RetainedTableInspector) InspectRetainedTables(ctx context.Context, request corecontracts.RetainedTableRequest) ([]corecontracts.RetainedTableResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	landlordNames, err := retainedNames(request.Landlord)
	if err != nil {
		return nil, fmt.Errorf("landlord table request: %w", err)
	}
	tenantNames, err := retainedNames(request.Tenant)
	if err != nil {
		return nil, fmt.Errorf("tenant table request: %w", err)
	}
	signatures, err := retainedNames(request.TenantMigrations)
	if err != nil {
		return nil, fmt.Errorf("tenant migration request: %w", err)
	}
	if len(landlordNames)+len(tenantNames) == 0 {
		return nil, nil
	}
	landlord := i.options.Landlord
	if err := i.options.ConnectionErrors[landlord]; err != nil {
		return nil, retainedStoreError(landlord, "resolve landlord", err)
	}
	configuration, ok := i.options.Connections[landlord]
	if !ok {
		return nil, retainedStoreError(landlord, "resolve landlord", retainedReason("connection is not configured"))
	}
	profile := retainedProfile{config: configuration}
	var results []corecontracts.RetainedTableResult
	var placements []corecontracts.RetainedTableResult
	resolved := map[string]retainedResolved{landlord: {profile: profile}}
	var landlordTables map[string]bool
	stage := "read table catalog"
	err = i.withStore(ctx, profile, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		landlordTables, err = retainedTableNames(ctx, tx, configuration)
		if err != nil {
			return err
		}
		if len(landlordNames) != 0 {
			result := corecontracts.RetainedTableResult{Scope: "landlord", Connection: landlord, Placement: "landlord"}
			retainedPresence(&result, landlordNames, configuration.Prefix, landlordTables)
			results = append(results, result)
		}
		if len(tenantNames) == 0 {
			return nil
		}
		stage = "enumerate tenant placements"
		placements, err = i.placements(ctx, tx, configuration)
		if err != nil {
			return err
		}
		for _, placement := range placements {
			if _, found := resolved[placement.Connection]; found {
				continue
			}
			p, err := i.resolve(ctx, tx, configuration, placement.Connection)
			resolved[placement.Connection] = retainedResolved{profile: p, err: err}
		}
		return ctx.Err()
	})
	if err != nil {
		return results, retainedStoreError(landlord, stage, err)
	}

	catalogues := map[string]retainedCatalogue{landlord: {tables: landlordTables}}
	for _, placement := range placements {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		p := resolved[placement.Connection]
		if !connectionName.MatchString(placement.Connection) {
			placement.Connection = "<invalid>"
		}
		if p.err != nil {
			placement.Err = retainedStoreError(placement.Connection, "resolve placement", p.err)
			results = append(results, placement)
			continue
		}
		catalogue, found := catalogues[placement.Connection]
		if !found || catalogue.signatures == nil && catalogue.err == nil && len(signatures) > 0 {
			catalogue.err = i.withStore(ctx, p.profile, func(ctx context.Context, tx *sql.Tx) error {
				var err error
				if catalogue.tables, err = retainedTableNames(ctx, tx, p.profile.config); err != nil {
					return err
				}
				if len(signatures) > 0 {
					catalogue.signatures, err = retainedSignatures(ctx, tx, p.profile.config, catalogue.tables)
				}
				return err
			})
			catalogues[placement.Connection] = catalogue
		}
		if catalogue.err != nil {
			placement.Err = retainedStoreError(placement.Connection, "read table catalog", catalogue.err)
		} else {
			retainedPresence(&placement, tenantNames, p.profile.config.Prefix, catalogue.tables)
			for _, signature := range signatures {
				if catalogue.signatures[signature] {
					placement.Recorded = append(placement.Recorded, signature)
				}
			}
		}
		results = append(results, placement)
	}
	return results, ctx.Err()
}

// retainedSignatures reads the store's tenant_migrations signatures; a store
// without that table records none.
func retainedSignatures(ctx context.Context, tx *sql.Tx, profile database.Config, tables map[string]bool) (map[string]bool, error) {
	out := map[string]bool{}
	if !tables[profile.Prefix+"tenant_migrations"] {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT signature FROM "+connection{config: profile}.table("tenant_migrations"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var signature string
		if err := rows.Scan(&signature); err != nil {
			return nil, err
		}
		out[signature] = true
	}
	return out, rows.Err()
}

func retainedNames(names []string) ([]string, error) {
	out := slices.Clone(names)
	for _, name := range out {
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsRune(name, 0) {
			return nil, errors.New("table names must be nonempty names without surrounding whitespace or NUL")
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func retainedPresence(result *corecontracts.RetainedTableResult, names []string, prefix string, tables map[string]bool) {
	for _, name := range names {
		if tables[prefix+name] {
			result.Present = append(result.Present, name)
		} else {
			result.Missing = append(result.Missing, name)
		}
	}
}

func (i *RetainedTableInspector) withStore(ctx context.Context, profile retainedProfile, inspect func(context.Context, *sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, i.options.Timeout)
	defer cancel()
	pool, err := openRetainedDatabase(ctx, profile, i.options.Timeout)
	if err != nil {
		return err
	}
	defer pool.Close()
	options := &sql.TxOptions{ReadOnly: true}
	if profile.config.Driver == "PostgreSQL" {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := pool.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return inspect(ctx, tx)
}

func (i *RetainedTableInspector) placements(ctx context.Context, tx *sql.Tx, profile database.Config) ([]corecontracts.RetainedTableResult, error) {
	c := connection{config: profile}
	rows, err := tx.QueryContext(ctx, "SELECT id, status, connection, pending_connection, cleanup_connection FROM "+c.table("tenants")+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	placements := []corecontracts.RetainedTableResult{{Scope: "tenant", Connection: i.options.Shared, Placement: "shared"}}
	for rows.Next() {
		var id uint
		var status, current, pending, cleanup sql.NullString
		if err := rows.Scan(&id, &status, &current, &pending, &cleanup); err != nil {
			return nil, err
		}
		for _, placement := range []struct{ name, role string }{{current.String, "current"}, {pending.String, "pending"}, {cleanup.String, "cleanup"}} {
			if placement.name == "" && placement.role != "current" {
				continue
			}
			placements = append(placements, corecontracts.RetainedTableResult{
				Scope: "tenant", Connection: placement.name, TenantID: id,
				TenantStatus: status.String, Placement: placement.role,
			})
		}
	}
	return placements, rows.Err()
}

func (i *RetainedTableInspector) resolve(ctx context.Context, tx *sql.Tx, landlord database.Config, name string) (retainedProfile, error) {
	if !connectionName.MatchString(name) {
		return retainedProfile{}, retainedReason("placement has an invalid connection name")
	}
	if err := i.options.ConnectionErrors[name]; err != nil {
		return retainedProfile{}, err
	}
	if profile, ok := i.options.Connections[name]; ok {
		return retainedProfile{config: profile}, nil
	}
	if !strings.HasPrefix(name, "tdb_") {
		return retainedProfile{}, retainedReason("connection is not configured")
	}
	c := connection{config: landlord}
	var d domain.Database
	var server sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT id, server, connection, engine, location FROM "+c.table("tenant_databases")+" WHERE connection = "+c.placeholder(1), name).Scan(&d.ID, &server, &d.Connection, &d.Engine, &d.Location)
	if errors.Is(err, sql.ErrNoRows) {
		return retainedProfile{}, retainedReason("provisioned database record is missing")
	}
	if err != nil {
		return retainedProfile{}, &retainedProblem{message: "provisioned database registry cannot be read", cause: err}
	}
	d.Server = server.String
	if !domain.ValidDatabaseID(d.ID) || d.Connection != name || d.Connection != domain.DatabaseConnection(d.ID) || d.Location == "" {
		return retainedProfile{}, retainedReason("provisioned database record is invalid")
	}
	switch d.Engine {
	case "SQLite":
		return retainedProfile{config: database.Config{Driver: "SQLite", Database: d.Location}}, nil
	case "PostgreSQL":
		if d.Server == "" {
			d.Server = domain.MainServer
		}
		name, ok := i.options.Servers[d.Server]
		if !ok {
			return retainedProfile{}, retainedReason("database server is no longer configured")
		}
		if err := i.options.ConnectionErrors[name]; err != nil {
			return retainedProfile{}, err
		}
		profile, ok := i.options.Connections[name]
		if !ok || profile.Driver != "PostgreSQL" {
			return retainedProfile{}, retainedReason("database server has no PostgreSQL connection profile")
		}
		profile.Prefix = ""
		return retainedProfile{config: profile, databaseOverride: d.Location}, nil
	default:
		return retainedProfile{}, retainedReason("provisioned database engine is unsupported")
	}
}

func retainedTableNames(ctx context.Context, tx *sql.Tx, profile database.Config) (map[string]bool, error) {
	query := "SELECT name FROM sqlite_master WHERE type = 'table'"
	var args []any
	if profile.Driver == "PostgreSQL" {
		schema := schemaName(connection{config: profile})
		var access bool
		err := tx.QueryRowContext(ctx, "SELECT pg_catalog.has_schema_privilege(oid, 'USAGE') FROM pg_catalog.pg_namespace WHERE nspname = $1", schema).Scan(&access)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, retainedReason("configured database schema is missing")
		}
		if err != nil {
			return nil, err
		}
		if !access {
			return nil, retainedReason("configured database schema is inaccessible")
		}
		query = "SELECT c.relname FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1 AND c.relkind IN ('r', 'p')"
		args = []any{schema}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables[name] = true
	}
	return tables, rows.Err()
}
