package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// Database is an isolated tenant database created by the platform. It is
// named by a random UUID, never by a tenant, so it can be reused by another
// tenant once it is free.
type Database struct {
	ID         string
	Server     string
	Connection string
	Engine     string
	Location   string
	CreatedAt  time.Time
}

var databaseID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidDatabaseID reports whether id is a lowercase canonical UUID.
func ValidDatabaseID(id string) bool { return databaseID.MatchString(id) }

// DatabaseConnection is the connection profile name for a database ID.
func DatabaseConnection(id string) string { return "tdb_" + strings.ReplaceAll(id, "-", "") }

// ShortID is the first block of the ID, enough to tell databases apart.
func (d Database) ShortID() string {
	if i := strings.IndexByte(d.ID, '-'); i > 0 {
		return d.ID[:i]
	}
	return d.ID
}

// MainServer is the server holding the shared database.
const MainServer = "main"

// DatabaseServer is a PostgreSQL server that isolated tenant databases can be
// created on. Connection is the administrative profile used to create and
// drop databases there; credentials never leave configuration.
type DatabaseServer struct {
	Key        string
	Label      string
	Connection string
}

// ErrServerMissing means a database's placement server is no longer configured.
var ErrServerMissing = errors.New("database server is not configured")
