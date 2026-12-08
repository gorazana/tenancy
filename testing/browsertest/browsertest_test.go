package browsertest

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	"github.com/goravel/framework/contracts/binding"
	contractsdatabase "github.com/goravel/framework/contracts/database"
	contractsorm "github.com/goravel/framework/contracts/database/orm"
	"github.com/goravel/framework/foundation"

	"github.com/gorazana/core/http/featuretest"

	tenancyconfig "github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/database/storage"
)

// The seam has exactly the signatures the generated packages_test.go uses
// (ADR-23 R59.6 §1).
func TestBrowserPackageSignatures(t *testing.T) {
	entry := featuretest.BrowserPackage{Key: "tenancy", Configure: Configure, Seed: Seed}
	if entry.Configure == nil || entry.Seed == nil {
		t.Fatal("browsertest seam is incomplete")
	}
}

type landlordORM struct {
	contractsorm.Orm
	path string
}

func (o landlordORM) Config() contractsdatabase.Config {
	return contractsdatabase.Config{Driver: "SQLite", Database: o.path}
}

// ADR-23 R60.11: Configure sets tenancy's TENANT_* values, and a run writes
// nothing outside the fixture's temporary root.
func TestRunWritesNothingOutsideItsRoot(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	for key := range Settings(root, "") {
		t.Setenv(key, "outside-"+key) // restored by Seed's cleanup, then by t
	}
	t.Cleanup(restore)
	landlord := filepath.Join(root, "central.sqlite")
	t.Setenv("APP_KEY", "0123456789abcdef0123456789abcdef")
	cfg := frameworkconfig.NewApplication(filepath.Join(root, "missing.env"))
	cfg.Add("database.default", "browser_fixture_1")
	cfg.Add("database.connections.browser_fixture_1", map[string]any{"driver": "sqlite", "database": landlord})
	app := &foundation.Application{Container: foundation.NewContainer()}
	app.Instance(binding.Config, cfg)
	previous := foundation.App
	foundation.App = app
	t.Cleanup(func() { foundation.App = previous })

	if Configure(nil) != nil {
		t.Fatal("Configure changed the builder")
	}
	placement, err := tenancyconfig.Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tenancyconfig.Apply(cfg, placement)
	if mode := cfg.GetString("tenancy.organisation_mode"); mode != "multi" {
		t.Fatalf("organisation mode = %q", mode)
	}
	if placement.SharedConnection != "browser_fixture_1" {
		t.Fatalf("shared connection = %q", placement.SharedConnection)
	}
	hosts, _ := cfg.Get("tenancy.landlord_domains").([]string)
	if !strings.Contains(strings.Join(hosts, ","), "127.0.0.1") {
		t.Fatalf("installation hosts = %v", hosts)
	}
	for _, key := range []string{"tenancy.lock_directory", "tenancy.database_directory"} {
		if dir := cfg.GetString(key); !within(root, dir) {
			t.Fatalf("%s = %q, outside the run's root %q", key, dir, root)
		}
	}
	// Taking a tenant lock writes its lock files.
	locks, err := storage.NewLocks(landlordORM{path: landlord}, cfg.GetString("tenancy.lock_directory"), storage.LockLimitsFrom(cfg))
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := locks.Acquire(context.Background(), "tenant:1", true)
	if err != nil {
		t.Fatal(err)
	}
	release()
	written := 0
	_ = filepath.WalkDir(filepath.Join(root, "tenancy"), func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			written++
		}
		return err
	})
	if written == 0 {
		t.Fatal("the run's lock files are not in its root")
	}
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 0 {
		t.Fatalf("the run wrote outside its root: %v, %v", entries, err)
	}
	restore()
	for key := range Settings(root, "") {
		if got := os.Getenv(key); got != "outside-"+key {
			t.Fatalf("%s = %q after the run; want the previous value", key, got)
		}
	}
}

func within(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
