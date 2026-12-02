package usecases

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type urlMetadata struct {
	contracts.AdministrationRepository
	rows      map[uint]contracts.TenantDetails
	requested []uint
	err       error
}

func (m *urlMetadata) TenantDetails(_ context.Context, id uint) (contracts.TenantDetails, error) {
	m.requested = append(m.requested, id)
	if m.err != nil {
		return contracts.TenantDetails{}, m.err
	}
	row, ok := m.rows[id]
	if !ok {
		return contracts.TenantDetails{}, domain.ErrNotFound
	}
	return row, nil
}

func urlFixture() (*urlMetadata, *URLs, context.Context) {
	metadata := &urlMetadata{rows: map[uint]contracts.TenantDetails{
		11: {Tenant: domain.Tenant{ID: 11, Connection: "shared", Status: domain.StatusActive}, Domains: []domain.Domain{{Host: "zeta.example.test"}, {Host: "alpha.example.test"}}},
		22: {Tenant: domain.Tenant{ID: 22, Connection: "isolated", Status: domain.StatusActive}, Domains: []domain.Domain{{Host: "other.example.test"}}},
	}}
	service := NewURLs(metadata, domain.PublicOriginConfig{AppURL: "https://platform.example.test/platform"})
	ctx := contracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(11)), "shared")
	return metadata, service, ctx
}

func TestTenantURLsUseScopedRegisteredCanonicalHost(t *testing.T) {
	metadata, service, ctx := urlFixture()
	// Untrusted context values cannot override the resolved tenant or origin.
	ctx = context.WithValue(ctx, struct{ name string }{"Host"}, "attacker.example.test")
	got, err := service.URL(ctx, "/messages/c/one?folder=messages#latest")
	if err != nil || got != "https://alpha.example.test/messages/c/one?folder=messages#latest" {
		t.Fatalf("registered URL = %q, %v", got, err)
	}
	if !reflect.DeepEqual(metadata.requested, []uint{11}) || metadata.rows[11].Domains[0].Host != "zeta.example.test" {
		t.Fatalf("wrong tenant or mutated metadata: %+v", metadata)
	}
	other := contracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(22)), "isolated")
	got, err = service.URL(other, "/inbox?folder=notifications")
	if err != nil || got != "https://other.example.test/inbox?folder=notifications" {
		t.Fatalf("second tenant URL = %q, %v", got, err)
	}
}

func TestTenantURLsSchemeComesOnlyFromTrustedConfiguration(t *testing.T) {
	metadata, _, ctx := urlFixture()
	for _, test := range []struct {
		name, app string
		secure    bool
		want      string
	}{
		{"http", "http://platform.example.test", false, "http://alpha.example.test/inbox"},
		{"secure session", "http://platform.example.test", true, "https://alpha.example.test/inbox"},
		{"https", "https://platform.example.test", false, "https://alpha.example.test/inbox"},
		{"explicit public port", "https://platform.example.test:8443", false, "https://alpha.example.test:8443/inbox"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := NewURLs(metadata, domain.PublicOriginConfig{AppURL: test.app, Secure: test.secure}).URL(ctx, "/inbox")
			if err != nil || got != test.want {
				t.Fatalf("URL = %q, %v", got, err)
			}
		})
	}
	for _, app := range []string{"", "/platform", "ftp://platform.example.test", "https://user:password@platform.example.test"} {
		if got, err := NewURLs(metadata, domain.PublicOriginConfig{AppURL: app, Secure: true}).URL(ctx, "/inbox"); got != "" || !errors.Is(err, corecontracts.ErrTenantUnavailable) {
			t.Fatalf("invalid configuration accepted: %q, %v", got, err)
		}
	}
}

func TestTenantURLsRequireAvailableMatchingScopeAndDomain(t *testing.T) {
	for _, name := range []string{"missing scope", "missing tenant", "wrong tenant", "stale connection", "suspended", "archived", "expired licence", "moving", "missing domain", "invalid domain", "metadata failure"} {
		t.Run(name, func(t *testing.T) {
			metadata, service, ctx := urlFixture()
			row := metadata.rows[11]
			switch name {
			case "missing scope":
				ctx = context.Background()
			case "missing tenant":
				delete(metadata.rows, 11)
			case "wrong tenant":
				row.Tenant.ID = 22
			case "stale connection":
				row.Tenant.Connection = "moved"
			case "suspended":
				row.Tenant.Status = domain.StatusSuspended
			case "archived":
				at := time.Now()
				row.Tenant.ArchivedAt = &at
			case "expired licence":
				row.Tenant.LicenseStatus = domain.LicenseExpired
			case "moving":
				row.Tenant.PendingConnection = "target"
			case "missing domain":
				row.Domains = nil
			case "invalid domain":
				row.Domains = []domain.Domain{{Host: "https://attacker.example.test/path"}}
			case "metadata failure":
				metadata.err = errors.New("private storage detail")
			}
			if name != "missing tenant" {
				metadata.rows[11] = row
			}
			got, err := service.URL(ctx, "/messages/c/one")
			if got != "" || !errors.Is(err, corecontracts.ErrTenantUnavailable) {
				t.Fatalf("unavailable tenant produced %q, %v", got, err)
			}
			if name == "missing scope" && len(metadata.requested) != 0 {
				t.Fatal("missing scope queried tenant metadata")
			}
		})
	}
}

func TestTenantURLsRejectOriginsAndUnsafePaths(t *testing.T) {
	for _, path := range []string{"", "messages/c/one", "https://attacker.example.test/inbox", "//attacker.example.test/inbox", "/\\attacker", "/%2f%2fattacker", "/%5cattacker", "/inbox\r\nHost: attacker", "/inbox%0d%0a"} {
		metadata, service, ctx := urlFixture()
		if got, err := service.URL(ctx, path); got != "" || !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("unsafe path %q produced %q, %v", path, got, err)
		}
		if len(metadata.requested) != 0 {
			t.Fatal("invalid path queried tenant metadata")
		}
	}
}

func TestTenantURLsFollowThePrimaryDomain(t *testing.T) {
	metadata, service, ctx := urlFixture()
	row := metadata.rows[11]
	row.Domains = []domain.Domain{{Host: "alpha.example.test"}, {Host: "zeta.example.test", Primary: true}}
	metadata.rows[11] = row
	if got, err := service.URL(ctx, "/inbox"); err != nil || got != "https://zeta.example.test/inbox" {
		t.Fatalf("primary URL = %q, %v", got, err)
	}
	row.Domains = []domain.Domain{{Host: "alpha.example.test", Primary: true}, {Host: "zeta.example.test"}}
	metadata.rows[11] = row
	if got, err := service.URL(ctx, "/inbox"); err != nil || got != "https://alpha.example.test/inbox" {
		t.Fatalf("switched primary URL = %q, %v", got, err)
	}
}

func TestTenantURLsNormalizeRegisteredDomains(t *testing.T) {
	metadata, service, ctx := urlFixture()
	row := metadata.rows[11]
	row.Domains = []domain.Domain{{Host: "BÜCHER.example"}}
	metadata.rows[11] = row
	if got, err := service.URL(ctx, "/inbox"); err != nil || got != "https://xn--bcher-kva.example/inbox" {
		t.Fatalf("IDNA URL = %q, %v", got, err)
	}
	row.Domains = []domain.Domain{{Host: "2001:db8::1"}}
	metadata.rows[11] = row
	if got, err := service.URL(ctx, "/inbox"); err != nil || got != "https://[2001:db8::1]/inbox" {
		t.Fatalf("IPv6 URL = %q, %v", got, err)
	}
}

func TestTenantURLsKeepExplicitSMTPInvitationPort(t *testing.T) {
	metadata, _, ctx := urlFixture()
	row := metadata.rows[11]
	row.Domains = []domain.Domain{{Host: "north.localhost", Primary: true}}
	metadata.rows[11] = row
	service := NewURLs(metadata, domain.PublicOriginConfig{AppURL: "http://127.0.0.1:3000"})
	got, err := service.URL(ctx, "/invitation/synthetic-token")
	if err != nil || got != "http://north.localhost:3000/invitation/synthetic-token" {
		t.Fatalf("invitation URL = %q, %v", got, err)
	}
}

func TestTenantURLsSharePublicOriginPolicyForInvitations(t *testing.T) {
	for _, tc := range []struct {
		name       string
		config     domain.PublicOriginConfig
		host, want string
	}{
		{"local defaults", domain.PublicOriginConfig{AppURL: "http://localhost", Environment: "local", LocalPort: "3000"}, "north.localhost", "http://north.localhost:3000/invitation/synthetic-token"},
		{"explicit public port", domain.PublicOriginConfig{AppURL: "http://127.0.0.1:3000", Environment: "local", LocalPort: "3100"}, "north.localhost", "http://north.localhost:3000/invitation/synthetic-token"},
		{"production default", domain.PublicOriginConfig{AppURL: "https://platform.example.test", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"production explicit default", domain.PublicOriginConfig{AppURL: "https://platform.example.test:443", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"production explicit public port", domain.PublicOriginConfig{AppURL: "https://platform.example.test:8443", Environment: "production", LocalPort: "3000"}, "north.example.test", "https://north.example.test:8443/invitation/synthetic-token"},
		{"production loopback config", domain.PublicOriginConfig{AppURL: "http://localhost", Environment: "production", LocalPort: "3000", Secure: true}, "north.example.test", "https://north.example.test/invitation/synthetic-token"},
		{"public tenant in local mode", domain.PublicOriginConfig{AppURL: "http://localhost", Environment: "local", LocalPort: "3000"}, "north.example.test", "http://north.example.test/invitation/synthetic-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata, _, ctx := urlFixture()
			row := metadata.rows[11]
			row.Domains = []domain.Domain{{Host: tc.host, Primary: true}}
			metadata.rows[11] = row
			ctx = context.WithValue(ctx, struct{ name string }{"Host"}, "attacker.example.test:9999")
			ctx = context.WithValue(ctx, struct{ name string }{"Forwarded"}, "proto=http;host=attacker.example.test:9999")
			got, err := NewURLs(metadata, tc.config).URL(ctx, "/invitation/synthetic-token")
			if err != nil || got != tc.want {
				t.Fatalf("invitation URL = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
