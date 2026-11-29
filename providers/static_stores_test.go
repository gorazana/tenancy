package providers

import (
	"slices"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/config"
)

type storesConfig struct {
	config.Config
	values map[string]any
}

// Get resolves dotted keys through nested maps, as the framework does.
func (c storesConfig) Get(key string, defaults ...any) any {
	var current any = c.values
	rest := key
	for rest != "" {
		values, ok := current.(map[string]any)
		if !ok {
			current = nil
			break
		}
		if value, exact := values[rest]; exact {
			current, rest = value, ""
			break
		}
		head, tail, _ := strings.Cut(rest, ".")
		if strings.HasPrefix(rest, "database.connections") && head == "database" {
			head, tail = "database.connections", strings.TrimPrefix(strings.TrimPrefix(rest, "database.connections"), ".")
		}
		current, rest = values[head], tail
	}
	if current != nil {
		return current
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return nil
}
func (c storesConfig) GetString(key string, defaults ...string) string {
	if value, ok := c.Get(key).(string); ok {
		return value
	}
	if len(defaults) > 0 {
		return defaults[0]
	}
	return ""
}

// Recheck 3 and 4: module:purge looks only at static profiles that can be
// tenant stores, and never at a SQLite profile whose file does not exist
// (opening it would create the file, even in a dry run).
func TestStaticTenantStoresAreSameEnginePlacementsThatExist(t *testing.T) {
	// Shaped like config/database.go: the engine is named by
	// diagnostic_driver and the driver is a constructor under "via".
	profile := func(engine, database string) map[string]any {
		return map[string]any{"diagnostic_driver": engine, "database": database, "prefix": "", "via": func() (any, error) { return nil, nil }}
	}
	existing := map[string]bool{"/data/tenant-a.sqlite": true}
	exists := func(name string) bool { return existing[name] }

	sqlite := storesConfig{values: map[string]any{"database.default": "sqlite", "database.connections": map[string]any{
		"sqlite": profile("sqlite", "/data/landlord.sqlite"), "postgres": profile("postgres", "starter"),
		"tenant_a": profile("sqlite", "/data/tenant-a.sqlite"), "tenant_gone": profile("sqlite", "/data/gone.sqlite"),
		"tdb_0123": profile("sqlite", "/data/tdb.sqlite"), "tsrv_eu": profile("sqlite", "/data/server.sqlite"),
	}}}
	if got := staticTenantStores(sqlite, "sqlite", exists); !slices.Equal(got, []string{"tenant_a"}) {
		t.Fatalf("SQLite candidates = %v", got)
	}

	postgres := storesConfig{values: map[string]any{"database.default": "landlord", "database.connections": map[string]any{
		"landlord": profile("postgres", "landlord"), "shared": profile("postgres", "shared"), "tenant_a": profile("postgres", "tenant_a"),
		"sqlite": profile("sqlite", "starter"), "tsrv_eu": profile("postgres", "postgres"),
	}}}
	// The shared store itself and the other engine's stock profile are never
	// candidates. The landlord default is one here: it is not the shared
	// store, so organisations can have been moved onto it and away again.
	if got := staticTenantStores(postgres, "shared", exists); !slices.Equal(got, []string{"landlord", "tenant_a"}) {
		t.Fatalf("PostgreSQL candidates = %v", got)
	}
}
