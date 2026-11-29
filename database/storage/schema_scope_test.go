package storage

import (
	"context"
	"testing"

	"github.com/goravel/framework/contracts/database"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/contracts/database/schema"
)

type recordingSchema struct {
	schema.Schema
	asked []string
	orm   orm.Orm
}

func (s *recordingSchema) HasTable(name string) bool {
	s.asked = append(s.asked, name)
	return false
}
func (s *recordingSchema) Orm() orm.Orm { return s.orm }

// parentOrm stands in for Goravel v1.18's cached named connection, whose
// Config is the parent connection's.
type parentOrm struct{ orm.Orm }

func (parentOrm) Config() database.Config {
	return database.Config{Driver: "PostgreSQL", Connection: "postgres", Schema: "public"}
}
func (o parentOrm) WithContext(context.Context) orm.Orm { return o }

// Goravel's PostgreSQL HasTable lists every schema; a disposable verification
// schema must not see the shared store's tables (or the reverse).
func TestSchemaScopedQualifiesUnqualifiedHasTable(t *testing.T) {
	inner := &recordingSchema{}
	scoped := schemaScoped{Schema: inner, config: database.Config{Driver: "PostgreSQL", Schema: "backup_verify_abc"}}
	scoped.HasTable("member_users")
	scoped.HasTable("other.member_users")
	if len(inner.asked) != 2 || inner.asked[0] != "backup_verify_abc.member_users" || inner.asked[1] != "other.member_users" {
		t.Fatalf("qualified names: %v", inner.asked)
	}
	// SQLite and schema-less profiles are asked as written.
	inner.asked = nil
	schemaScoped{Schema: inner, config: database.Config{Driver: "SQLite"}}.HasTable("member_users")
	if len(inner.asked) != 1 || inner.asked[0] != "member_users" {
		t.Fatalf("SQLite names: %v", inner.asked)
	}
}

// A migration that reads Orm().Config() on a verification store must see
// that store's schema, not the shared store's (Goravel's cached connection
// reports its parent's configuration).
func TestSchemaScopedOrmReportsTheConnectionsOwnConfig(t *testing.T) {
	inner := &recordingSchema{orm: parentOrm{}}
	scoped := schemaScoped{Schema: inner, config: database.Config{Driver: "PostgreSQL", Connection: "backup_verify_abc", Schema: "backup_verify_abc"}}
	for _, config := range []database.Config{scoped.Orm().Config(), scoped.Orm().WithContext(context.Background()).Config()} {
		if config.Schema != "backup_verify_abc" || config.Connection != "backup_verify_abc" {
			t.Fatalf("config = %+v", config)
		}
	}
}
