package config

import (
	"reflect"
	"testing"
)

func envFrom(values map[string]string) func(string, any) any {
	return func(key string, def any) any {
		if value, ok := values[key]; ok {
			return value
		}
		return def
	}
}

func TestLandlordPool(t *testing.T) {
	defaults := map[string]any{"max_idle_conns": 5, "max_open_conns": 20, "conn_max_idletime": 3600, "conn_max_lifetime": 1800}
	if got := LandlordPool(envFrom(nil)); !reflect.DeepEqual(got, defaults) {
		t.Fatalf("defaults = %v, want %v", got, defaults)
	}
	// Invalid input falls back; max open can never become unlimited.
	invalid := envFrom(map[string]string{"DB_MAX_OPEN_CONNS": "0", "DB_MAX_IDLE_CONNS": "abc", "DB_CONN_MAX_IDLE_TIME": "-5", "DB_CONN_MAX_LIFETIME": "soon"})
	if got := LandlordPool(invalid); !reflect.DeepEqual(got, defaults) {
		t.Fatalf("invalid input = %v, want defaults %v", got, defaults)
	}
	overrides := envFrom(map[string]string{"DB_MAX_OPEN_CONNS": "100", "DB_MAX_IDLE_CONNS": "10", "DB_CONN_MAX_IDLE_TIME": "0", "DB_CONN_MAX_LIFETIME": "60"})
	want := map[string]any{"max_idle_conns": 10, "max_open_conns": 100, "conn_max_idletime": 0, "conn_max_lifetime": 60}
	if got := LandlordPool(overrides); !reflect.DeepEqual(got, want) {
		t.Fatalf("overrides = %v, want %v", got, want)
	}
}
