package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database/driver"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/tenancy/domain"
)

// Provisioner creates isolated tenant databases on the shared connection's
// engine: a SQLite file named by the database ID, or a PostgreSQL database on
// the shared server using the shared credentials. It registers each one as a
// runtime connection profile through core/database.AddConnection, serialised
// with every profile read (PA-03); profiles are never repointed.
type Provisioner struct {
	Manager   *Manager
	Config    config.Config
	Directory string
	// Servers are the placement servers by key, including domain.MainServer
	// (whose connection is the shared one).
	Servers map[string]domain.DatabaseServer
}

func (p *Provisioner) server(key string) (domain.DatabaseServer, bool) {
	if key == "" {
		key = domain.MainServer
	}
	server, ok := p.Servers[key]
	return server, ok
}

// Available reports whether a server is reachable and uses the shared engine;
// extra servers are PostgreSQL only.
func (p *Provisioner) Available(server domain.DatabaseServer) bool {
	known, ok := p.server(server.Key)
	if !ok {
		return false
	}
	shared, err := p.Manager.Engine(p.Manager.SharedConnection())
	if err != nil {
		return false
	}
	if known.Key == domain.MainServer {
		return true
	}
	engine, err := p.Manager.Engine(known.Connection)
	return err == nil && engine == shared && engine == "PostgreSQL"
}

// Create makes a new empty database for id on server and registers its connection.
func (p *Provisioner) Create(ctx context.Context, id string, server domain.DatabaseServer) (domain.Database, error) {
	if !domain.ValidDatabaseID(id) {
		return domain.Database{}, domain.ErrInvalid
	}
	server, ok := p.server(server.Key)
	if !ok || !p.Available(server) {
		return domain.Database{}, fmt.Errorf("%w: database server %q is not available", domain.ErrInvalid, server.Key)
	}
	engine, err := p.Manager.Engine(p.Manager.SharedConnection())
	if err != nil {
		return domain.Database{}, err
	}
	d := domain.Database{ID: id, Server: server.Key, Connection: domain.DatabaseConnection(id), Engine: engine, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	switch engine {
	case "SQLite":
		if err := os.MkdirAll(p.Directory, 0o750); err != nil {
			return domain.Database{}, fmt.Errorf("prepare tenant database folder: %w", err)
		}
		d.Location = filepath.Join(p.Directory, id+".sqlite")
		file, err := os.OpenFile(d.Location, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if err != nil {
			return domain.Database{}, fmt.Errorf("create tenant database file: %w", err)
		}
		if err := file.Close(); err != nil {
			return domain.Database{}, err
		}
	case "PostgreSQL":
		admin, err := p.Manager.connection(server.Connection)
		if err != nil {
			return domain.Database{}, err
		}
		d.Location = d.Connection
		if _, err := admin.pool.ExecContext(ctx, "CREATE DATABASE "+quote(d.Location)); err != nil {
			return domain.Database{}, fmt.Errorf("create tenant database: %w", err)
		}
	default:
		return domain.Database{}, fmt.Errorf("%w: cannot create %s tenant databases", domain.ErrInvalid, engine)
	}
	if err := p.Register(d); err != nil {
		return domain.Database{}, err
	}
	return d, nil
}

// Register adds the connection profile for a recorded database, once. It is
// serialised with every profile read (core/database/connections.go) and never
// repoints an existing profile; a concurrent registration of the same record
// writes identical values.
func (p *Provisioner) Register(d domain.Database) error {
	if d.Connection != domain.DatabaseConnection(d.ID) || d.Location == "" {
		return errors.New("invalid tenant database record")
	}
	if coredatabase.HasConnection(p.Config, d.Connection) {
		// Another caller (or process start-up) registered it; a miss cached
		// before that is stale either way (PERF-F15d).
		p.Manager.clearMiss(d.Connection)
		return nil
	}
	name := d.Connection
	var values map[string]any
	switch d.Engine {
	case "SQLite":
		values = map[string]any{
			"database": d.Location, "prefix": "", "singular": false,
			"via": func() (driver.Driver, error) { return coredatabase.Sqlite(name) },
		}
	case "PostgreSQL":
		server, ok := p.server(d.Server)
		if !ok {
			return fmt.Errorf("database server %q is no longer configured", d.Server)
		}
		value := func(key string, def ...any) any {
			return coredatabase.ConnectionValue(p.Config, server.Connection, key, def...)
		}
		values = map[string]any{
			"host": value("host"), "port": value("port"), "database": d.Location,
			"username": value("username"), "password": value("password"),
			"sslmode": value("sslmode", "disable"), "schema": value("schema", "public"),
			"prefix": "", "singular": false,
			"via": func() (driver.Driver, error) { return coredatabase.Postgres(name) },
		}
	default:
		return fmt.Errorf("unsupported tenant database engine %q", d.Engine)
	}
	coredatabase.AddConnection(p.Config, name, values)
	// The new database is reachable at once, even if this name was looked
	// up (and missed) just before (PERF-F15d).
	p.Manager.clearMiss(name)
	return nil
}

// Drop deletes a platform-created database after checking it holds no tenant
// rows: the SQLite file (with its journal files) or the PostgreSQL database,
// ending any other sessions on it. Deleting rather than reusing leaves no
// earlier tenant's data in freed pages or later backups.
func (p *Provisioner) Drop(ctx context.Context, d domain.Database) error {
	if !domain.ValidDatabaseID(d.ID) || d.Connection != domain.DatabaseConnection(d.ID) || d.Connection == p.Manager.SharedConnection() {
		return errors.New("only platform-created tenant databases can be dropped")
	}
	if err := p.Register(d); err != nil {
		return err
	}
	unused, err := p.Manager.Unused(ctx, d.Connection)
	if err != nil {
		return fmt.Errorf("inspect tenant database before deleting: %w", err)
	}
	if !unused {
		return errors.New("tenant database still holds tenant data")
	}
	p.Manager.forget(d.Connection)
	switch d.Engine {
	case "SQLite":
		if filepath.Dir(d.Location) != filepath.Clean(p.Directory) || filepath.Base(d.Location) != d.ID+".sqlite" {
			return errors.New("tenant database file is outside the database folder")
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if err := os.Remove(d.Location + suffix); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	case "PostgreSQL":
		server, ok := p.server(d.Server)
		if !ok {
			return fmt.Errorf("database server %q is no longer configured", d.Server)
		}
		admin, err := p.Manager.connection(server.Connection)
		if err != nil {
			return err
		}
		if _, err := admin.pool.ExecContext(ctx, "DROP DATABASE IF EXISTS "+quote(d.Location)+" WITH (FORCE)"); err != nil {
			return fmt.Errorf("delete tenant database: %w", err)
		}
	default:
		return fmt.Errorf("unsupported tenant database engine %q", d.Engine)
	}
	return nil
}

// Probe reaches a recorded database without creating anything and returns its
// storage identity token, so callers can tell whether a server was repointed.
// A missing SQLite file is reported, never created.
func (p *Provisioner) Probe(ctx context.Context, d domain.Database) (string, error) {
	switch d.Engine {
	case "SQLite":
		if _, err := os.Stat(d.Location); err != nil {
			return "", fmt.Errorf("database file is missing: %w", err)
		}
	case "PostgreSQL":
		if _, ok := p.server(d.Server); !ok {
			return "", domain.ErrServerMissing
		}
	}
	if err := p.Register(d); err != nil {
		return "", err
	}
	c, err := p.Manager.connection(d.Connection)
	if err != nil {
		return "", err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.pool.PingContext(probe); err != nil {
		return "", err
	}
	return c.identityToken(probe)
}
