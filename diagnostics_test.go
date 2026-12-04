package tenancymodule

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	contractsconfig "github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database/driver"
	contractsfoundation "github.com/goravel/framework/contracts/foundation"
	frameworkfoundation "github.com/goravel/framework/foundation"
	sqlitecontracts "github.com/goravel/sqlite/contracts"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/module"
	tenancyconfig "github.com/gorazana/tenancy/config"
)

type diagnosticTestApp struct {
	contractsfoundation.Application
	config    contractsconfig.Config
	container *frameworkfoundation.Container
}

func (a *diagnosticTestApp) MakeConfig() contractsconfig.Config { return a.config }
func (a *diagnosticTestApp) Make(key any) (any, error)          { return a.container.Make(key) }
func (a *diagnosticTestApp) Instance(key, value any)            { a.container.Instance(key, value) }

func diagnosticFixture(t *testing.T, profile map[string]any) (contractsconfig.Config, string) {
	t.Helper()
	directory := t.TempDir()
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("TENANT_SHARED_CONNECTION", "landlord")
	t.Setenv("TENANT_DATABASE_SERVERS", "")
	t.Setenv("TENANT_LOCK_DIRECTORY", filepath.Join(directory, "must-not-create-locks"))
	t.Setenv("TENANT_DATABASE_DIRECTORY", filepath.Join(directory, "must-not-create-databases"))
	config := frameworkconfig.NewApplication(filepath.Join(directory, "missing.env"))
	profile["database"] = filepath.Join(directory, "missing", "landlord.sqlite")
	profile["via"] = func() (driver.Driver, error) {
		t.Fatal("diagnostic construction invoked the runtime driver factory")
		return nil, nil
	}
	config.Add("database", map[string]any{"default": "landlord", "connections": map[string]any{"landlord": profile}})
	previous := frameworkfoundation.App
	frameworkfoundation.App = &diagnosticTestApp{config: config, container: frameworkfoundation.NewContainer()}
	t.Cleanup(func() { frameworkfoundation.App = previous })
	return config, directory
}

func TestRetainedDiagnosticConstructionDoesNotOpenStoresOrInvokeRuntimeFactories(t *testing.T) {
	_, directory := diagnosticFixture(t, map[string]any{"diagnostic_driver": "sqlite"})
	inspector, err := retainedTableInspector()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inspector.InspectTables(context.Background(), module.TableRequest{}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("diagnostic construction created files: %v (%v)", entries, err)
	}
}

func TestRetainedDiagnosticConstructionIsPassive(t *testing.T) {
	previous := frameworkfoundation.App
	frameworkfoundation.App = nil
	t.Cleanup(func() { frameworkfoundation.App = previous })
	inspector, err := retainedTableInspector()
	if err != nil || inspector == nil {
		t.Fatalf("construction without runtime state = %v, %v", inspector, err)
	}
	if results, err := inspector.InspectTables(t.Context(), module.TableRequest{}); err != nil || len(results) != 0 {
		t.Fatalf("empty request consulted runtime state: %v, %v", results, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inspector.InspectTables(ctx, module.TableRequest{Installation: []string{"archive_settings"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request consulted runtime state: %v", err)
	}
}

func TestRetainedDiagnosticSelectedUnidentifiedDriversRemainUnavailable(t *testing.T) {
	for _, engine := range []string{"", "unknown"} {
		t.Run("driver_"+engine, func(t *testing.T) {
			diagnosticFixture(t, map[string]any{"diagnostic_driver": engine, "password": "must-remain-private"})
			inspector, err := retainedTableInspector()
			if err != nil {
				t.Fatalf("profile error prevented diagnostic construction: %v", err)
			}
			results, err := inspector.InspectTables(t.Context(), module.TableRequest{Installation: []string{"archive_settings"}})
			if err == nil || !strings.Contains(err.Error(), "configuration") || len(results) != 0 {
				t.Fatalf("selected unknown engine must be unavailable, without table facts: %v; %v", results, err)
			}
			if strings.Contains(err.Error(), "must-remain-private") {
				t.Fatal("configuration error exposed a credential")
			}
		})
	}
}

func TestRetainedDiagnosticSelectedMultipleWritersRemainUnavailable(t *testing.T) {
	diagnosticFixture(t, map[string]any{
		"diagnostic_driver": "sqlite",
		"write":             []sqlitecontracts.Config{{Database: "first.sqlite"}, {Database: "second.sqlite"}},
	})
	inspector, err := retainedTableInspector()
	if err != nil {
		t.Fatalf("profile error prevented diagnostic construction: %v", err)
	}
	results, err := inspector.InspectTables(t.Context(), module.TableRequest{Installation: []string{"archive_settings"}})
	if err == nil || !strings.Contains(err.Error(), "configuration") || len(results) != 0 {
		t.Fatalf("multiple writers must not silently inspect just the first: %v; %v", results, err)
	}
}

func diagnosticDatabase(t *testing.T, filename string, statements ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	pool, err := sql.Open("sqlite3", filename)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, statement := range statements {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatalf("synthetic diagnostic database: %v", err)
		}
	}
}

func TestRetainedDiagnosticUnusedProfilesDoNotSuppressLandlordEvidence(t *testing.T) {
	for _, test := range []struct {
		name    string
		profile map[string]any
	}{
		{"unknown_driver", map[string]any{"diagnostic_driver": "unknown", "password": "must-remain-private"}},
		{"multiple_writers", map[string]any{"diagnostic_driver": "sqlite", "write": []sqlitecontracts.Config{{Database: "first.sqlite"}, {Database: "second.sqlite"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, _ := diagnosticFixture(t, map[string]any{"diagnostic_driver": "sqlite"})
			diagnosticDatabase(t, coredatabase.ConnectionString(cfg, "landlord", "database"), `CREATE TABLE archive_settings (value TEXT)`)
			test.profile["via"] = func() (driver.Driver, error) {
				t.Fatal("unused diagnostic profile invoked its runtime factory")
				return nil, nil
			}
			if !coredatabase.AddConnection(cfg, "analytics", test.profile) {
				t.Fatal("could not register synthetic analytics profile")
			}
			inspector, err := retainedTableInspector()
			if err != nil {
				t.Fatalf("unused profile blocked inspection: %v", err)
			}
			results, err := inspector.InspectTables(t.Context(), module.TableRequest{Installation: []string{"archive_settings"}})
			if err != nil || len(results) != 1 || results[0].Err != nil || !reflect.DeepEqual(results[0].Present, []string{"archive_settings"}) {
				t.Fatalf("healthy landlord evidence lost: %#v; %v", results, err)
			}
		})
	}
}

func TestRetainedDiagnosticSelectedProfileFailureKeepsHealthyPlacements(t *testing.T) {
	cfg, _ := diagnosticFixture(t, map[string]any{"diagnostic_driver": "sqlite"})
	diagnosticDatabase(t, coredatabase.ConnectionString(cfg, "landlord", "database"),
		`CREATE TABLE tenants (id INTEGER PRIMARY KEY, status TEXT, connection TEXT, pending_connection TEXT, cleanup_connection TEXT)`,
		`CREATE TABLE archive_settings (value TEXT)`,
		`CREATE TABLE archive_items (tenant_id INTEGER)`,
		`INSERT INTO tenants VALUES (1, 'archived', 'unavailable', '', ''), (2, 'active', 'landlord', '', '')`,
	)
	if !coredatabase.AddConnection(cfg, "unavailable", map[string]any{"diagnostic_driver": "unknown", "password": "must-remain-private"}) {
		t.Fatal("could not register synthetic unavailable profile")
	}
	inspector, err := retainedTableInspector()
	if err != nil {
		t.Fatalf("one unavailable placement blocked all inspection: %v", err)
	}
	results, err := inspector.InspectTables(t.Context(), module.TableRequest{Installation: []string{"archive_settings"}, Scoped: []string{"archive_items"}})
	if err != nil || len(results) != 4 {
		t.Fatalf("partial inspection = %#v; %v", results, err)
	}
	for _, result := range results {
		if result.Connection == "unavailable" {
			if result.Err == nil || len(result.Present)+len(result.Missing) != 0 || strings.Contains(result.Err.Error(), "must-remain-private") {
				t.Errorf("unavailable placement made table claims or leaked configuration: %#v", result)
			}
			continue
		}
		want := []string{"archive_items"}
		if result.Scope == module.InstallationStore {
			want = []string{"archive_settings"}
		}
		if result.Err != nil || !reflect.DeepEqual(result.Present, want) || len(result.Missing) != 0 {
			t.Errorf("healthy placement evidence lost: %#v", result)
		}
	}
}

func TestRetainedDiagnosticInspectionReadsConfiguredServerWithoutConnecting(t *testing.T) {
	config, directory := diagnosticFixture(t, map[string]any{"diagnostic_driver": "sqlite"})
	t.Setenv("TENANT_DATABASE_SERVERS", "extra")
	t.Setenv("TENANT_SERVER_EXTRA_HOST", "example.invalid")
	t.Setenv("TENANT_SERVER_EXTRA_USERNAME", "inspection")
	t.Setenv("TENANT_SERVER_EXTRA_PASSWORD", "synthetic-private-value")
	inspector, err := retainedTableInspector()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inspector.InspectTables(t.Context(), module.TableRequest{Installation: []string{"archive_settings"}}); err == nil {
		t.Fatal("missing diagnostic store was reported available")
	}
	placement, err := tenancyconfig.Resolve(config)
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := placement.Connections["tsrv_extra"]
	if !ok || profile["diagnostic_driver"] != "postgres" {
		t.Fatal("configured server lacks explicit diagnostic engine metadata")
	}
	metadata, err := diagnosticWriter(diagnosticProfile{Config: config, prefix: "database.connections.tsrv_extra.", values: profile}, "tsrv_extra", "postgres")
	if err != nil || metadata.Driver != "PostgreSQL" || metadata.Host != "example.invalid" || metadata.Port != 5432 || metadata.Username != "inspection" {
		t.Fatal("resolved server profile did not materialize its diagnostic writer")
	}
	if config.Get("tenancy") != nil || coredatabase.HasConnection(config, "tsrv_extra") {
		t.Fatal("passive inspection wrote to application configuration")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("server profile construction created files: %v (%v)", entries, err)
	}
}
