package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/schema"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/module"
	"github.com/gorazana/core/module/manifest"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

type fixtureMigration struct {
	Signature string
	Tables    []tenancycontracts.TenantTableDefinition
	Up        func(context.Context, schema.Schema) error
}

func fixtureRegistry(t *testing.T, migrations []fixtureMigration) *module.Registry {
	t.Helper()
	var tables []string
	var points []coredatabase.ScopedMigration
	for _, migration := range migrations {
		points = append(points, coredatabase.ScopedMigration{Signature: migration.Signature, Up: migration.Up})
		for _, table := range migration.Tables {
			tables = append(tables, table.Name)
		}
	}
	r := module.NewRegistry(fixtureCore())
	if len(migrations) != 0 {
		r = module.NewRegistry(fixtureCore(), fixtureModule(t, "fixture", tables))
		coredatabase.ScopedMigrations.Add(r.Registrar("fixture"), points...)
	}
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	return r
}
func fixtureCore() module.Module {
	return module.New([]byte(fmt.Sprintf("{\"schema\":2,\"key\":\"core\",\"package\":%q,\"version\":%q,\"core\":%q,\"title\":\"Core\",\"summary\":\"Storage fixture\"}", manifest.CorePackage, module.CoreVersion, "^"+module.CoreVersion)))
}
func fixtureModule(t *testing.T, key string, tables []string) module.Module {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"schema": 2, "key": key, "package": "example.com/" + key, "version": "0.1.0", "core": "^" + module.CoreVersion, "title": key, "summary": "Storage fixture", "storage": map[string]any{"scoped": tables}})
	if err != nil {
		t.Fatal(err)
	}
	return module.New(raw)
}
func (f fixture) fixtureMigrations() []fixtureMigration {
	var out []fixtureMigration
	for _, migration := range f.manager.migrations {
		out = append(out, fixtureMigration{Signature: migration.Signature, Up: migration.Up})
	}
	for _, name := range f.manager.tables {
		out[0].Tables = append(out[0].Tables, tenancycontracts.TenantTableDefinition{Name: name})
	}
	return out
}
func fixtureSnapshotSchemas(t *testing.T, m *Manager) []tenancycontracts.TenantTableDefinition {
	t.Helper()
	tables, err := m.SnapshotSchemas(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return tables
}

// The schema double reads its own live SQL store, like the production
// Goravel Schema implementation. Namespace handling is also tested directly
// against the actual pinned framework grammar in schema_metadata_test.go.
func (s *testSchema) metadataConnection(name string) (connection, string) {
	c := connection{pool: s.orm.pool, config: s.orm.configuration}
	if namespace, table, qualified := strings.Cut(name, "."); qualified {
		c.config.Schema, name = namespace, table
	}
	return c, c.config.Prefix + name
}
func (s *testSchema) GetColumns(name string) ([]driver.Column, error) {
	c, physical := s.metadataConnection(name)
	names, err := c.columnNames(context.Background(), physical)
	if err != nil {
		return nil, err
	}
	out := make([]driver.Column, 0, len(names))
	for _, name := range names {
		out = append(out, driver.Column{Name: name})
	}
	return out, nil
}
func (s *testSchema) GetIndexes(name string) ([]driver.Index, error) {
	c, physical := s.metadataConnection(name)
	keys, err := c.primaryKeys(context.Background(), physical)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}
	return []driver.Index{{Primary: true, Unique: true, Columns: keys}}, nil
}
