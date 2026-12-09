package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	"github.com/gorazana/core/facades"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	landlordmigrations "github.com/gorazana/tenancy/database/migrations/landlord"
)

// TEN-01: each tenant has exactly one primary domain. A subprocess gives this
// scenario its own application, as in TestLandlordBrowserAdministration.
func TestTenantPrimaryDomain(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	const marker = "STARTER_TENANT_PRIMARY_DOMAIN_TEST"
	if os.Getenv(marker) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		command := exec.Command(executable, "-test.run=^TestTenantPrimaryDomain$", "-test.v")
		command.Env = append(os.Environ(), marker+"=1", "TENANT_DATABASE_DIRECTORY="+t.TempDir())
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("isolated primary domain test failed: %v\n%s", err, output)
		}
		return
	}
	config := facades.Config()
	directory := t.TempDir()
	password := "Primary-domain-password-349!"
	settings := map[string]any{
		"labels.product": "", "database.default": "sqlite", "database.connections.sqlite.database": filepath.Join(directory, "landlord.sqlite"),
		"session.default": "file", "session.files": filepath.Join(directory, "sessions"), "session.gc_interval": -1,
		"hashing.bcrypt.rounds": 4, "AUTH_SEED_EMAIL": "primary-domain@example.test", "AUTH_SEED_PASSWORD": password, "AUTH_SEED_NAME": "Landlord administrator",
		"TENANT_SHARED_CONNECTION": "sqlite", "TENANT_LOCK_DIRECTORY": filepath.Join(directory, "locks"), "TENANT_BACKGROUND_TRANSFERS": false,
		"TENANT_LANDLORD_DOMAINS": "localhost", "APP_HOST": "localhost", "APP_URL": "http://localhost", "app.env": "testing", "app.debug": false, "http.host": "localhost", "http.url": "http://localhost",
	}
	for key, value := range settings {
		previous := config.Get(key)
		config.Add(key, value)
		t.Cleanup(func() { config.Add(key, previous) })
	}
	app := fixture.Boot(t)
	fixture.InstallLocalisation(t, app)
	if err := app.MakeArtisan().Call("migrate"); err != nil {
		t.Fatal(err)
	}
	if err := app.MakeArtisan().Call(fixture.InstallModulesCommand(t, app)); err != nil {
		t.Fatal(err)
	}
	if err := app.MakeArtisan().Call("db:seed"); err != nil {
		t.Fatal(err)
	}
	router, synthetic := fixture.LandlordRoute(t, app, "primary-domain@example.test")
	client := &apiClient{t: t, router: router, cookies: map[string]*http.Cookie{}}
	if synthetic {
		client.request("GET", "/api/admin/tenants", "localhost", nil, 200)
	} else {
		client.request("GET", "/login", "localhost", nil, 200)
		client.request("POST", "/api/login", "localhost", map[string]any{"email": "primary-domain@example.test", "password": password}, 200)
		client.request("GET", "/api/me", "localhost", nil, 200)
	}
	first := decodeTenant(t, client.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "First", "slug": "first", "host": "created-first.example.test"}, 201))
	second := decodeTenant(t, client.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "Second", "slug": "second", "host": "created-second.example.test"}, 201))
	pool, err := facades.Orm().DB()
	if err != nil {
		t.Fatal(err)
	}
	primaries := func() map[string]bool {
		t.Helper()
		rows, err := pool.Query("SELECT host, is_primary FROM tenant_domains")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		flags := map[string]bool{}
		for rows.Next() {
			var host string
			var primary bool
			if err := rows.Scan(&host, &primary); err != nil {
				t.Fatal(err)
			}
			flags[host] = primary
		}
		return flags
	}
	// Creation saves each tenant's primary domain (ADR-23 R62.3).
	if got := primaries(); fmt.Sprint(got) != "map[created-first.example.test:true created-second.example.test:true]" {
		t.Fatalf("created domains = %v", got)
	}
	// The upgrade below starts from domains stored before the flag existed.
	if _, err = pool.Exec("DELETE FROM tenant_domains"); err != nil {
		t.Fatal(err)
	}

	// Upgrade: domains stored before the flag existed get their lexically
	// first host as primary, so links keep pointing where they did.
	migration := &landlordmigrations.AddTenantPrimaryDomains{}
	if err = migration.Down(); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		host string
		id   uint
	}{{"zeta-first.example.test", first.ID}, {"alpha-first.example.test", first.ID}, {"only-second.example.test", second.ID}} {
		if _, err = pool.Exec("INSERT INTO tenant_domains (host, tenant_id) VALUES (?, ?)", row.host, row.id); err != nil {
			t.Fatal(err)
		}
	}
	if err = migration.Up(); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"alpha-first.example.test": true, "zeta-first.example.test": false, "only-second.example.test": true}
	if got := primaries(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("backfill = %v, want %v", got, want)
	}
	// Re-running keeps an operator's choice and refuses nothing.
	flag := func(host string) {
		t.Helper()
		if _, err := pool.Exec("UPDATE tenant_domains SET is_primary = FALSE WHERE tenant_id = ?", first.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec("UPDATE tenant_domains SET is_primary = TRUE WHERE tenant_id = ? AND host = ?", first.ID, host); err != nil {
			t.Fatal(err)
		}
	}
	flag("zeta-first.example.test")
	if err = migration.Up(); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	if got := primaries(); !got["zeta-first.example.test"] || got["alpha-first.example.test"] {
		t.Fatalf("re-run overrode the primary: %v", got)
	}
	flag("alpha-first.example.test")

	urls, err := facades.Resolve[tenancycontracts.TenantURLs](tenancycontracts.TenantURLsBinding)
	if err != nil {
		t.Fatal(err)
	}
	link := func() string {
		t.Helper()
		scoped := tenancycontracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(first.ID)), first.Connection)
		got, err := urls.URL(scoped, "/inbox")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := link(); got != "http://alpha-first.example.test/inbox" {
		t.Fatalf("link before the switch = %q", got)
	}
	path := fmt.Sprintf("/admin/tenants/%d", first.ID)
	post := func(action, host string) {
		t.Helper()
		client.landlordBrowser("POST", path+action, "localhost", url.Values{"_token": {client.token}, "host": {host}}, 303)
	}
	domainProps := func() []any {
		t.Helper()
		body, _ := client.landlordBrowser("GET", path+"?tab=domains", "localhost", nil, 200)
		return tenantPageProps(t, body)["domains"].([]any)
	}
	// Removing the primary while another domain remains is refused.
	post("/domains/remove", "alpha-first.example.test")
	if body, _ := client.landlordBrowser("GET", path+"?tab=domains", "localhost", nil, 200); !strings.Contains(body, "Make another domain primary before removing this one.") {
		t.Fatal("the refused removal did not explain itself")
	}
	if _, ok := primaries()["alpha-first.example.test"]; !ok {
		t.Fatal("the primary domain was removed")
	}
	// The switch is atomic and links follow it.
	post("/domains/primary", "zeta-first.example.test")
	if got := fmt.Sprint(domainProps()); got != "[map[host:alpha-first.example.test primary:false] map[host:zeta-first.example.test primary:true]]" {
		t.Fatalf("page domains = %s", got)
	}
	if got := link(); got != "http://zeta-first.example.test/inbox" {
		t.Fatalf("link after the switch = %q", got)
	}
	var shown struct {
		Tenant struct {
			PrimaryDomain string `json:"primary_domain"`
			Domains       []struct {
				Host    string `json:"host"`
				Primary bool   `json:"primary"`
			} `json:"domains"`
		} `json:"tenant"`
	}
	if err = json.Unmarshal(client.request("GET", fmt.Sprintf("/api/admin/tenants/%d", first.ID), "localhost", nil, 200), &shown); err != nil ||
		shown.Tenant.PrimaryDomain != "zeta-first.example.test" || len(shown.Tenant.Domains) != 2 || !shown.Tenant.Domains[1].Primary || shown.Tenant.Domains[0].Primary {
		t.Fatalf("API tenant = %+v %v", shown, err)
	}
	var listed struct {
		Tenants []struct {
			ID            uint   `json:"id"`
			PrimaryDomain string `json:"primary_domain"`
		} `json:"tenants"`
	}
	if err = json.Unmarshal(client.request("GET", "/api/admin/tenants", "localhost", nil, 200), &listed); err != nil || len(listed.Tenants) != 2 ||
		listed.Tenants[0].PrimaryDomain != "zeta-first.example.test" || listed.Tenants[1].PrimaryDomain != "only-second.example.test" {
		t.Fatalf("API list = %+v %v", listed, err)
	}
	// The former primary can now go; the last domain can always go, and the
	// next domain added becomes primary.
	post("/domains/remove", "alpha-first.example.test")
	post("/domains/remove", "zeta-first.example.test")
	post("/domains", "new-first.example.test")
	if got := fmt.Sprint(domainProps()); got != "[map[host:new-first.example.test primary:true]]" {
		t.Fatalf("domains after re-adding = %s", got)
	}
	if got := link(); got != "http://new-first.example.test/inbox" {
		t.Fatalf("link after re-adding = %q", got)
	}
	// Another tenant's domain is never made primary here.
	post("/domains/primary", "only-second.example.test")
	if got := primaries(); !got["only-second.example.test"] || !got["new-first.example.test"] {
		t.Fatalf("a foreign host changed primaries: %v", got)
	}
}
