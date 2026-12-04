package config

import (
	"path/filepath"
	"testing"

	frameworkconfig "github.com/goravel/framework/config"
	frameworkfoundation "github.com/goravel/framework/foundation"
)

func TestResolveAndApplyUseTheSuppliedConfiguration(t *testing.T) {
	previous := frameworkfoundation.App
	frameworkfoundation.App = nil
	t.Cleanup(func() { frameworkfoundation.App = previous })
	t.Setenv("TENANT_SHARED_CONNECTION", "")
	t.Setenv("TENANT_DATABASE_SERVERS", "")
	t.Setenv("TENANT_DEFAULT_NAME", "Explicit configuration")
	cfg := frameworkconfig.NewApplication(filepath.Join(t.TempDir(), "missing.env"))
	cfg.Add("database.default", "explicit_store")
	p, err := Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Get("tenancy") != nil {
		t.Fatal("Resolve wrote to configuration")
	}
	Apply(cfg, p)
	if got := cfg.GetString("tenancy.shared_connection"); got != "explicit_store" {
		t.Fatalf("shared connection = %q", got)
	}
	if got := cfg.GetString("tenancy.default_name"); got != "Explicit configuration" {
		t.Fatalf("default name = %q", got)
	}
}
