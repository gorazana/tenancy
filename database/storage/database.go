package storage

import (
	"context"

	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/kernel/errs"
)

// StoreOf answers where a tenant connection's rows live, for
// tenancy.Stores.Locate (ADR-23 R45, R60.7): the connection, registered in
// database.connections when it returns (a recorded isolated database is
// registered on first use), and that connection's configured prefix. It
// does not open the connection. A name that cannot be registered is
// Unavailable: the store cannot be reached.
func (m *Manager) StoreOf(ctx context.Context, connection string) (coretenancy.Store, error) {
	if err := ctx.Err(); err != nil {
		return coretenancy.Store{}, errs.Wrap(err, errs.Unavailable, "tenancy.store.unavailable")
	}
	if err := m.validateConnection(connection); err != nil {
		if errs.KindOf(err) == errs.Unavailable {
			return coretenancy.Store{}, err
		}
		return coretenancy.Store{}, errs.Wrap(err, errs.Unavailable, "tenancy.store.unavailable")
	}
	return coretenancy.Store{Connection: connection, Prefix: coredatabase.ConnectionString(m.config, connection, "prefix")}, nil
}
