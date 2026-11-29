package domain

import "testing"

func TestPublicOriginUsesTrustedPublicPortsAndNarrowLocalFallback(t *testing.T) {
	for _, tc := range []struct {
		name       string
		config     PublicOriginConfig
		host, want string
	}{
		{"local defaults", PublicOriginConfig{AppURL: "http://localhost", Environment: "local", LocalPort: "3000"}, "north.localhost", "http://north.localhost:3000/invitation/synthetic-token"},
		{"development override", PublicOriginConfig{AppURL: "http://127.0.0.1", Environment: "development", LocalPort: "3100"}, "north.localhost", "http://north.localhost:3100/invitation/synthetic-token"},
		{"explicit public port", PublicOriginConfig{AppURL: "http://127.0.0.1:3000/platform?ignored=1", Environment: "local", LocalPort: "3100"}, "north.localhost", "http://north.localhost:3000/invitation/synthetic-token"},
		{"production default", PublicOriginConfig{AppURL: "https://platform.example.test", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"production explicit default", PublicOriginConfig{AppURL: "https://platform.example.test:443", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"production explicit public port", PublicOriginConfig{AppURL: "https://platform.example.test:8443", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test:8443/invitation/synthetic-token"},
		{"staging listener", PublicOriginConfig{AppURL: "https://platform.example.test", Environment: "staging", LocalPort: "9000"}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"production loopback", PublicOriginConfig{AppURL: "http://localhost", Environment: "production", LocalPort: "3000", Secure: true}, "north.localhost", "https://north.localhost/invitation/synthetic-token"},
		{"public tenant in local mode", PublicOriginConfig{AppURL: "http://localhost", Environment: "local", LocalPort: "3000"}, "north.example.test", "http://north.example.test/invitation/synthetic-token"},
		{"public origin in local mode", PublicOriginConfig{AppURL: "https://platform.example.test", Environment: "local", LocalPort: "3000"}, "north.localhost", "https://north.localhost/invitation/synthetic-token"},
		{"explicit local proxy", PublicOriginConfig{AppURL: "http://localhost:80", Environment: "local", LocalPort: "3000"}, "north.localhost", "http://north.localhost/invitation/synthetic-token"},
		{"IPv6 local", PublicOriginConfig{AppURL: "http://localhost", Environment: "local", LocalPort: "3000"}, "::1", "http://[::1]:3000/invitation/synthetic-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := NewPublicOrigin(tc.config)
			got, err := origin.URL(tc.host, "/invitation/synthetic-token")
			if !origin.Valid() || err != nil || got != tc.want {
				t.Fatalf("URL = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestPublicOriginRejectsInvalidConfigurationAndUnsafeDestinations(t *testing.T) {
	for _, appURL := range []string{"", "//platform.example.test", "ftp://platform.example.test", "https://operator:synthetic@platform.example.test", "http://platform.example.test:99999", "https://:443"} {
		origin := NewPublicOrigin(PublicOriginConfig{AppURL: appURL})
		if origin.Valid() {
			t.Fatal("invalid origin was accepted")
		}
		if got, err := origin.URL("north.example.test", "/dashboard"); err == nil || got != "" {
			t.Fatal("invalid origin exposed a destination")
		}
	}
	origin := NewPublicOrigin(PublicOriginConfig{AppURL: "https://platform.example.test"})
	for _, path := range []string{"", "relative", "//attacker.example.test", "https://attacker.example.test", "/%2f%2fattacker", "/%5cattacker", "/inbox%0d%0a"} {
		if ValidTenantPath(path) {
			t.Fatalf("unsafe path was accepted: %q", path)
		}
		if got, err := origin.URL("north.example.test", path); err == nil || got != "" {
			t.Fatalf("unsafe path produced %q", got)
		}
	}
	if got, err := origin.URL("https://attacker.example.test", "/dashboard"); err == nil || got != "" {
		t.Fatal("a URL was accepted as tenant host")
	}
}
