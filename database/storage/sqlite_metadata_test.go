package storage

import (
	"slices"
	"testing"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
	frameworkschema "github.com/goravel/framework/database/schema"
	"github.com/goravel/sqlite"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sqliteMetadataDriver struct {
	driver.Driver
	config database.Config
}

func (d sqliteMetadataDriver) Pool() database.Pool {
	return database.Pool{Writers: []database.Config{d.config}}
}
func (d sqliteMetadataDriver) Grammar() driver.Grammar {
	return sqlite.NewGrammar(nil, d.config.Prefix)
}
func (sqliteMetadataDriver) Processor() driver.Processor { return sqlite.NewProcessor() }

type sqliteMetadataORM struct {
	orm.Orm
	db *gormio.DB
}

func (o sqliteMetadataORM) Query() orm.Query { return sqliteMetadataQuery{db: o.db} }

type sqliteMetadataQuery struct {
	orm.Query
	db *gormio.DB
}

func (q sqliteMetadataQuery) Raw(query string, args ...any) orm.Query {
	q.db = q.db.Raw(query, args...)
	return q
}
func (q sqliteMetadataQuery) Scan(result any) error { return q.db.Scan(result).Error }

type metadataSchemaConnection struct{ schema.Schema }

func (s metadataSchemaConnection) Connection(string) schema.Schema { return s.Schema }

func TestSQLiteCompositePrimaryKeyLiveMetadata(t *testing.T) {
	f := newFixture(t)
	c, err := f.manager.connection(f.manager.SharedConnection())
	if err != nil {
		t.Fatal(err)
	}
	// Use the actual pinned grammar, processor and GORM SQL scan, not the
	// ordinary storage test's metadata double.
	db, err := gormio.Open(sqlite.Open(c.config.Database), &gormio.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	facade, err := frameworkschema.NewSchema(nil, nil, sqliteMetadataORM{db: db}, sqliteMetadataDriver{config: c.config}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.manager.schema = metadataSchemaConnection{facade}
	_, err = c.pool.ExecContext(t.Context(), "CREATE TABLE composite_metadata (tenant_id INTEGER NOT NULL, id INTEGER NOT NULL, PRIMARY KEY(id,tenant_id))")
	if err != nil {
		t.Fatal(err)
	}
	table, err := f.manager.activeTable(t.Context(), c, "composite_metadata")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(table.Columns, []string{"tenant_id", "id"}) || !slices.Equal(table.PrimaryKey, []string{"id", "tenant_id"}) {
		t.Fatalf("live metadata: %+v", table)
	}
	_, err = c.pool.ExecContext(t.Context(), "CREATE TABLE keyless_metadata (tenant_id INTEGER NOT NULL, id INTEGER NOT NULL)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.activeTable(t.Context(), c, "keyless_metadata"); err == nil {
		t.Fatal("accepted keyless table")
	}
}
