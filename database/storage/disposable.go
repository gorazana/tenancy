package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/goravel/framework/contracts/database/driver"
	corecontracts "github.com/gorazana/core/contracts"
	coredatabase "github.com/gorazana/core/database"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

func disposableName(operation string) string {
	sum := sha256.Sum256([]byte(operation))
	return "backup_verify_" + hex.EncodeToString(sum[:12])
}
func (m *Manager) Disposable(ctx context.Context, tenant uint, operation string, consume func(context.Context, corecontracts.TenantRestoreSession) error) (result error) {
	if tenant == 0 || operation == "" || consume == nil {
		return errors.New("disposable restore requires an operation and tenant")
	}
	if err := m.RecoverDisposable(ctx, operation); err != nil {
		return err
	}
	name := disposableName(operation)
	shared, err := m.connection(m.shared)
	if err != nil {
		return err
	}
	values := map[string]any{"prefix": "", "singular": false}
	if configured, ok := coredatabase.ConnectionProfile(m.config, m.shared); ok {
		maps.Copy(values, configured)
	}
	if shared.config.Driver == "SQLite" {
		directory, err := filepath.Abs(m.config.GetString("tenancy.database_directory", filepath.Join("storage", "tenants")))
		if err != nil {
			return err
		}
		if err = os.MkdirAll(directory, 0700); err != nil {
			return err
		}
		file, err := os.OpenFile(filepath.Join(directory, name+".sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err = file.Close(); err != nil {
			return err
		}
		values["database"] = filepath.Join(directory, name+".sqlite")
		values["via"] = func() (driver.Driver, error) { return coredatabase.Sqlite(name) }
	} else {
		if _, err = shared.pool.ExecContext(ctx, "CREATE SCHEMA "+quote(name)); err != nil {
			return err
		}
		values["schema"] = name
		values["via"] = func() (driver.Driver, error) { return coredatabase.Postgres(name) }
	}
	// This operation-derived profile is never repointed to another store. Its
	// values depend only on the operation, so a profile an earlier attempt
	// left behind is identical and kept.
	coredatabase.AddConnection(m.config, name, values)
	m.clearMiss(name)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := m.RecoverDisposable(cleanup, operation)
		if result == nil {
			result = err
		}
	}()
	if err = m.Migrate(ctx, name); err != nil {
		return err
	}
	scoped := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant)), name)
	return consume(scoped, &disposableSession{manager: m, tenant: tenant, connection: name})
}
func (m *Manager) RecoverDisposable(ctx context.Context, operation string) error {
	if operation == "" {
		return errors.New("disposable restore operation is required")
	}
	name := disposableName(operation)
	shared, err := m.connection(m.shared)
	if err != nil {
		return err
	}
	m.forget(name)
	if shared.config.Driver == "PostgreSQL" {
		_, err = shared.pool.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quote(name)+" CASCADE")
		return err
	}
	directory, err := filepath.Abs(m.config.GetString("tenancy.database_directory", filepath.Join("storage", "tenants")))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err = root.Remove(name + ".sqlite" + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

type disposableSession struct {
	manager    *Manager
	tenant     uint
	connection string
}

func (s *disposableSession) TenantID() uint    { return s.tenant }
func (s *disposableSession) IsSuspended() bool { return true }
func (s *disposableSession) Import(ctx context.Context, source uint, reader corecontracts.TenantRestoreSource, marker corecontracts.TenantRestoreMarker) error {
	return s.manager.ImportSnapshot(ctx, source, reader, marker)
}
func (s *disposableSession) HasReceipt(ctx context.Context, marker corecontracts.TenantRestoreMarker) (bool, error) {
	return s.manager.RestoreReceipt(ctx, marker)
}
func (s *disposableSession) Snapshot(ctx context.Context, consume func(corecontracts.TenantSnapshotReader) error) error {
	return s.manager.Snapshot(ctx, consume)
}
func (s *disposableSession) Activate(context.Context) error {
	return errors.New("disposable restore stores cannot be activated")
}
func (s *disposableSession) Remove(ctx context.Context) error {
	return s.manager.Cleanup(ctx, s.connection, s.tenant)
}

func (m *Manager) CleanupDisposableFiles(ctx context.Context, tenant uint, operation string, consume func(context.Context) error) error {
	if tenant == 0 || consume == nil {
		return errors.New("disposable cleanup requires a trusted tenant and callback")
	}
	scoped := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(tenant)), disposableName(operation))
	if err := consume(scoped); err != nil {
		return err
	}
	return m.RecoverDisposable(ctx, operation)
}
