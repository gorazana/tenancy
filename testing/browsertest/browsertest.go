// Package browsertest is tenancy's browser test support (ADR-23 R59.6 §4,
// R59.8.2). The generated tests/browser/packages_test.go lists it; tenancy's
// non-test code never imports it.
package browsertest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/providers"
	"github.com/gorazana/tenancy/usecases"
)

// Tenant names and slug of the synthetic browser tenant.
const (
	TenantName = "Acme"
	TenantSlug = "acme"
	OwnerName  = "Synthetic owner"
)

// Configure sets tenancy's TENANT_* settings for a browser run (ADR-23
// R60.11), before core's featuretest.BrowserFixture creates the application:
// every path tenancy writes (SQLite lock files, isolated tenant databases)
// lies in the fixture's temporary root, the directory of its landlord SQLite
// database; the shared store is the fixture's own connection; the run is
// multi-tenant with 127.0.0.1 and localhost as installation hosts. Seed
// restores the previous values when the test ends. b is returned unchanged.
func Configure(b foundation.ApplicationBuilder) foundation.ApplicationBuilder {
	configured.Lock()
	defer configured.Unlock()
	configured.err = nil
	cfg := facades.Config()
	connection := cfg.GetString("database.default")
	database := coredatabase.ConnectionString(cfg, connection, "database")
	if connection == "" || database == "" || !filepath.IsAbs(database) {
		configured.err = errors.New("tenancy browser settings need the fixture's SQLite connection with an absolute database path")
		return b
	}
	for key, value := range Settings(filepath.Dir(database), connection) {
		if _, saved := configured.previous[key]; !saved {
			previous, set := os.LookupEnv(key)
			configured.previous[key] = savedEnv{value: previous, set: set}
		}
		if err := os.Setenv(key, value); err != nil {
			configured.err = err
			return b
		}
	}
	return b
}

// Settings are the TENANT_* values of a browser run whose temporary root is
// root and whose landlord connection is connection.
func Settings(root, connection string) map[string]string {
	return map[string]string{
		"TENANT_ORGANISATION_MODE":  "multi",
		"TENANT_SHARED_CONNECTION":  connection,
		"TENANT_LANDLORD_DOMAINS":   "127.0.0.1,localhost",
		"TENANT_LOCK_DIRECTORY":     filepath.Join(root, "tenancy", "locks"),
		"TENANT_DATABASE_DIRECTORY": filepath.Join(root, "tenancy", "tenants"),
		"TENANT_LOGO_DISK":          "local",
	}
}

type savedEnv struct {
	value string
	set   bool
}

// configured remembers what Configure replaced, for Seed to restore.
var configured = struct {
	sync.Mutex
	previous map[string]savedEnv
	err      error
}{previous: map[string]savedEnv{}}

// restore puts back the environment Configure replaced.
func restore() {
	configured.Lock()
	defer configured.Unlock()
	for key, saved := range configured.previous {
		if saved.set {
			_ = os.Setenv(key, saved.value)
		} else {
			_ = os.Unsetenv(key)
		}
	}
	configured.previous = map[string]savedEnv{}
}

// Seed creates the synthetic tenant featuretest.BrowserTenantHost with its
// owner featuretest.BrowserOwnerEmail through tenancy's one create use case
// (ADR-23 R62.3), as System with no operator (R59.8.2): the tenant, its host
// and the owner invitation in one Administration.Create call, as in
// production (R43). Without accounts, or with a provider that cannot
// invite, the tenant is still created and no invitation is sent. A tenant
// already on the host is kept.
func Seed(t *testing.T, app foundation.Application) {
	t.Helper()
	t.Cleanup(restore)
	configured.Lock()
	err := configured.err
	configured.Unlock()
	if err != nil {
		t.Fatalf("tenancy browser settings: %v", err)
	}
	ctx := kernelscope.With(context.Background(), kernelscope.Scope{Tenant: 0, Actor: kernelscope.Actor{Kind: kernelscope.System}})
	repo, err := resolve[contracts.Repository](app, contracts.RepositoryBinding)
	if err != nil {
		t.Fatalf("tenancy browser seed: %v", err)
	}
	if existing, err := repo.FindByHost(ctx, featuretest.BrowserTenantHost); err == nil && existing != nil {
		return
	}
	admin, err := resolve[*usecases.Administration](app, providers.AdministrationBinding)
	if err != nil {
		t.Fatalf("tenancy browser seed: %v", err)
	}
	tenant, outcome, err := admin.Create(ctx, usecases.TenantInput{Name: TenantName, Slug: TenantSlug, Host: featuretest.BrowserTenantHost, OwnerName: OwnerName, OwnerEmail: featuretest.BrowserOwnerEmail})
	if tenant == nil {
		t.Fatalf("tenancy browser seed: create tenant: %v", err)
	}
	if err != nil && !errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		t.Fatalf("tenancy browser seed: create tenant: %v", err)
	}
	switch outcome.Status {
	case usecases.OwnerNotSent:
		if !outcome.Unsupported {
			t.Fatalf("tenancy browser seed: invite owner: %s", outcome.Reason)
		}
		t.Logf("tenancy browser seed: no owner invitation: %s", outcome.Reason)
	case usecases.OwnerLink:
		// The identity provider's own seed step accepts the invitation from
		// captured mail; a link that was not mailed is never logged.
		t.Log("tenancy browser seed: the owner invitation was not mailed")
	}
}

func resolve[T any](app foundation.Application, key string) (T, error) {
	var zero T
	value, err := app.Make(key)
	if err != nil {
		return zero, err
	}
	typed, ok := value.(T)
	if !ok {
		return zero, errors.New("tenancy browser seed: unexpected binding type for " + key)
	}
	return typed, nil
}
