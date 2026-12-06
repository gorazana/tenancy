package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/orm"
	frameworkschema "github.com/goravel/framework/database/schema"
	"github.com/goravel/postgres"
)

type postgresMetadataDriver struct {
	driver.Driver
	config database.Config
}

func (d postgresMetadataDriver) Pool() database.Pool {
	return database.Pool{Writers: []database.Config{d.config}}
}
func (d postgresMetadataDriver) Grammar() driver.Grammar   { return postgres.NewGrammar(d.config.Prefix) }
func (postgresMetadataDriver) Processor() driver.Processor { return postgres.NewProcessor() }

// metadataQueries records the actual pinned PostgreSQL grammar's SQL, so
// schema qualification and prefix handling are checked without requiring a
// disposable PostgreSQL server. Different namespaces return different shapes.
type metadataQueries struct {
	orm.Orm
	queries []string
}

func (o *metadataQueries) Query() orm.Query { return metadataQuery{owner: o} }

type metadataQuery struct {
	orm.Query
	owner *metadataQueries
	query string
}

func (q metadataQuery) Raw(query string, _ ...any) orm.Query {
	q.query = query
	return q
}

func (q metadataQuery) Scan(value any) error {
	q.owner.queries = append(q.owner.queries, q.query)
	column, keys := "shared_only", "id,tenant_id"
	if strings.Contains(q.query, "nspname = 'verify_schema'") {
		column, keys = "selected_only", "tenant_id,id"
	} else if strings.Contains(q.query, "nspname = 'archive'") {
		column, keys = "archive_only", "tenant_id,id"
	} else if !strings.Contains(q.query, "nspname = 'shared_schema'") {
		return errors.New("unexpected metadata namespace")
	}
	switch result := value.(type) {
	case *[]driver.DBColumn:
		*result = []driver.DBColumn{{Name: "tenant_id"}, {Name: "id"}, {Name: column}}
	case *[]driver.DBIndex:
		*result = []driver.DBIndex{{Name: "notes_pkey", Columns: keys, Primary: true, Unique: true}}
	default:
		return errors.New("unexpected metadata destination")
	}
	return nil
}

func TestPostgreSQLMetadataUsesSelectedSchemaAndSinglePrefix(t *testing.T) {
	for _, tc := range []struct {
		name, configured, table, namespace, column string
		keys                                       []string
	}{
		{"selected", "verify_schema", "notes", "verify_schema", "selected_only", []string{"tenant_id", "id"}},
		{"explicit", "verify_schema", "archive.notes", "archive", "archive_only", []string{"tenant_id", "id"}},
		{"driver default", "", "notes", "shared_schema", "shared_only", []string{"id", "tenant_id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queries := &metadataQueries{}
			parent := database.Config{Driver: "PostgreSQL", Connection: "shared", Schema: "shared_schema", Prefix: "app_"}
			facade, err := frameworkschema.NewSchema(nil, nil, queries, postgresMetadataDriver{config: parent}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// The unqualified control really reaches the parent's namespace.
			control, err := facade.GetColumns("notes")
			if err != nil || len(control) != 3 || control[2].Name != "shared_only" {
				t.Fatalf("unqualified control = %+v, %v", control, err)
			}
			queries.queries = nil
			selected := database.Config{Driver: "PostgreSQL", Connection: "verification", Schema: tc.configured, Prefix: "app_"}
			scoped := schemaScoped{Schema: facade, config: selected}
			columns, err := scoped.GetColumns(tc.table)
			if err != nil || len(columns) != 3 || columns[2].Name != tc.column {
				t.Fatalf("selected columns = %+v, %v", columns, err)
			}
			indexes, err := scoped.GetIndexes(tc.table)
			if err != nil || len(indexes) != 1 || !indexes[0].Primary || !slices.Equal(indexes[0].Columns, tc.keys) {
				t.Fatalf("selected indexes = %+v, %v", indexes, err)
			}
			if len(queries.queries) != 2 {
				t.Fatalf("metadata queries = %v", queries.queries)
			}
			for _, query := range queries.queries {
				if !strings.Contains(query, "nspname = '"+tc.namespace+"'") || !strings.Contains(query, "relname = 'app_notes'") || strings.Contains(query, "app_app_") {
					t.Fatalf("metadata namespace or prefix changed: %s", query)
				}
			}
		})
	}
}
