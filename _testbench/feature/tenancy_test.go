package feature_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fixture "app/tests/packages/tenancy/feature/fixture"
	"github.com/goravel/framework/contracts/database/driver"
	"github.com/goravel/framework/contracts/route"
	sqlitefacades "github.com/goravel/sqlite/facades"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
	landlordmigrations "github.com/gorazana/tenancy/database/migrations/landlord"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

type apiClient struct {
	t       *testing.T
	router  route.Route
	cookies map[string]*http.Cookie
	token   string
}

func (c *apiClient) request(method, path, host string, input any, want int) []byte {
	c.t.Helper()
	var body []byte
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			c.t.Fatal(err)
		}
	}
	return c.requestBytes(method, path, host, body, want)
}
func (c *apiClient) requestBytes(method, path, host string, body []byte, want int) []byte {
	c.t.Helper()
	request := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader(body))
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("X-CSRF-TOKEN", c.token)
	}
	for _, cookie := range c.cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	c.router.ServeHTTP(recorder, request)
	response := recorder.Result()
	defer response.Body.Close()
	for _, cookie := range response.Cookies() {
		c.cookies[cookie.Name] = cookie
	}
	if token := response.Header.Get("X-CSRF-TOKEN"); token != "" {
		c.token = token
	}
	result, err := io.ReadAll(response.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if response.StatusCode != want {
		c.t.Fatalf("%s %s host=%s: status %d want %d; %s", method, path, host, response.StatusCode, want, result)
	}
	return result
}
func decodeTenant(t *testing.T, body []byte) domain.Tenant {
	t.Helper()
	var response struct {
		Tenant domain.Tenant `json:"tenant"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Tenant.ID == 0 {
		t.Fatalf("missing tenant: %s", body)
	}
	return response.Tenant
}
func TestDefenderTenantIsolationTransfersDomainsAndExistingAuthentication(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	config := facades.Config()
	directory := t.TempDir()
	password := "Tenant-test-password-349!"
	settings := map[string]any{
		"labels.product": "", "app.env": "testing", "database.default": "sqlite", "database.connections.sqlite.database": filepath.Join(directory, "landlord.sqlite"),
		"session.default": "file", "session.files": filepath.Join(directory, "sessions"), "session.gc_interval": -1,
		"hashing.bcrypt.rounds": 4, "AUTH_SEED_EMAIL": "tenant-admin@example.test", "AUTH_SEED_PASSWORD": password, "AUTH_SEED_NAME": "Tenant administrator",
		"TENANT_SHARED_CONNECTION": "sqlite", "TENANT_LOCK_DIRECTORY": filepath.Join(directory, "locks"),
	}
	for _, name := range []string{"tenant", "tenant_alias"} {
		name := name
		settings["database.connections."+name] = map[string]any{"database": filepath.Join(directory, "tenant.sqlite"), "prefix": "", "singular": false, "via": func() (driver.Driver, error) { return sqlitefacades.Sqlite(name) }}
	}
	for key, value := range settings {
		previous := config.Get(key)
		config.Add(key, value)
		t.Cleanup(func() { config.Add(key, previous) })
	}
	app := fixture.Boot(t)
	// Owner invitations are accepted through Defender's accept route with
	// the link from captured mail (ADR-23 R59.4 case 2).
	fixture.CaptureMail(app)
	if !featuretest.ModuleInstalled(app, "access") {
		t.Skip("this integration exercises Defender's login cookies, password persistence and member schema; provider-independent Tenancy features run separately")
	}
	if _, err := facades.Resolve[coretenancy.Stores](coretenancy.StoresBinding); err != nil {
		t.Fatalf("tenancy.stores is not registered: %v", err)
	}
	if err := app.MakeArtisan().Call("migrate"); err != nil {
		t.Fatal(err)
	}
	// Native landlord migrations must reverse safely in foreign-key order and
	// recreate their own tables without changing auth's user tables.
	landlord := &landlordmigrations.CreateLandlordTenancyTables{}
	metadata := &landlordmigrations.AddLandlordAdministrationMetadata{}
	if err := metadata.Down(); err != nil {
		t.Fatal(err)
	}
	if err := landlord.Down(); err != nil {
		t.Fatalf("landlord rollback failed: %v", err)
	}
	for _, table := range []string{"tenants", "tenant_domains", "tenant_memberships", "tenant_landlord_access", "tenant_tiers", "tenant_database_claims"} {
		if app.MakeSchema().HasTable(table) {
			t.Fatalf("rollback left landlord table %s", table)
		}
	}
	if !app.MakeSchema().HasTable("users") {
		t.Fatal("tenancy rollback touched auth users")
	}
	if err := landlord.Up(); err != nil {
		t.Fatalf("landlord recreation failed: %v", err)
	}
	// An interrupted initial migration can leave only the first metadata tables.
	if err := app.MakeSchema().DropIfExists("tenant_database_claims"); err != nil {
		t.Fatal(err)
	}
	if err := (&landlordmigrations.CreateLandlordTenancyTables{}).Up(); err != nil {
		t.Fatalf("partial metadata migration did not resume: %v", err)
	}
	if err := (&landlordmigrations.CreateLandlordTenancyTables{}).Up(); err != nil {
		t.Fatalf("metadata migration was not idempotent: %v", err)
	}
	if err := metadata.Up(); err != nil {
		t.Fatal(err)
	}
	if err := metadata.Up(); err != nil {
		t.Fatalf("metadata additive retry: %v", err)
	}
	// The recreated domain table needs its primary flag again.
	if err := (&landlordmigrations.AddTenantPrimaryDomains{}).Up(); err != nil {
		t.Fatal(err)
	}
	// The recreated tenants table needs its purpose column again (idempotent).
	if err := (&landlordmigrations.AddTenantPurpose{}).Up(); err != nil {
		t.Fatal(err)
	}
	if err := app.MakeArtisan().Call(fixture.InstallModulesCommand(t, app)); err != nil {
		t.Fatal(err)
	}
	if err := app.MakeArtisan().Call("db:seed"); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"tenant:migrate --landlord", "tenant:migrate --all"} {
		if err := app.MakeArtisan().Call(command); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
	}
	admin := &apiClient{t: t, router: app.MakeRoute(), cookies: map[string]*http.Cookie{}}
	admin.request("GET", "/api/admin/tenants", "localhost", nil, 401)
	admin.request("GET", "/api/workspace", "localhost", nil, 401)
	admin.request("GET", "/login", "localhost", nil, 200)
	if admin.token == "" {
		t.Fatal("login page did not expose session CSRF token")
	}
	admin.request("POST", "/api/login", "localhost", map[string]any{"email": "tenant-admin@example.test", "password": password}, 200)
	admin.request("GET", "/api/me", "localhost", nil, 200)
	validToken := admin.token
	admin.token = ""
	admin.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "No CSRF", "slug": "no-csrf"}, 419)
	admin.token = validToken
	admin.request("GET", "/api/me", "localhost", nil, 200)
	for _, payload := range []string{`{"name":`, `{"name":"Bad","slug":"bad","unexpected":true}`, `{"name":"Bad","slug":"bad"}{"name":"Second"}`} {
		admin.requestBytes("POST", "/api/admin/tenants", "localhost", []byte(payload), 422)
	}
	admin.requestBytes("POST", "/api/admin/tenants", "localhost", []byte(`{"name":"`+strings.Repeat("x", 65537)+`","slug":"large"}`), 413)
	admin.request("GET", "/api/workspace", "localhost", nil, 409)
	// The web address is required (ADR-23 R62.3).
	admin.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "No host", "slug": "no-host"}, 422)
	a := decodeTenant(t, admin.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "Tenant A", "slug": "tenant-a", "host": "tenant-a.example.test"}, 201))
	b := decodeTenant(t, admin.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "Tenant B", "slug": "tenant-b", "host": "tenant-b.example.test"}, 201))
	admin.request("POST", "/api/admin/tenants", "localhost", map[string]any{"name": "Taken", "slug": "taken", "host": "tenant-a.example.test"}, 409)
	if err := app.MakeArtisan().Call(fmt.Sprintf("tenant:migrate --tenant %d", a.ID)); err != nil {
		t.Fatal(err)
	}

	// Licence metadata rollback must leave the core directory/access tables intact.
	if err := metadata.Down(); err != nil {
		t.Fatal(err)
	}
	upgradePool, err := facades.Orm().DB()
	if err != nil {
		t.Fatal(err)
	}
	var beforeAccess int
	if err = upgradePool.QueryRow("SELECT COUNT(*) FROM tenant_landlord_access").Scan(&beforeAccess); err != nil || beforeAccess != 2 {
		t.Fatalf("rollback lost access rows: %d %v", beforeAccess, err)
	}
	if err = metadata.Up(); err != nil {
		t.Fatal(err)
	}
	var afterAccess int
	if err = upgradePool.QueryRow("SELECT COUNT(*) FROM tenant_landlord_access").Scan(&afterAccess); err != nil || afterAccess != beforeAccess {
		t.Fatalf("upgrade lost access rows: %d %v", afterAccess, err)
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		t.Fatal(err)
	}
	administration, err := facades.Resolve[*usecases.Administration]("tenancy.administration")
	if err != nil {
		t.Fatal(err)
	}
	ownerIDs := map[uint]uint{}
	preferences, err := facades.Resolve[corecontracts.WorkspacePreferences](corecontracts.WorkspacePreferencesBinding)
	if err != nil {
		t.Fatal(err)
	}
	// Each tenant's owner is invited through security.Accounts in the
	// tenant's entered scope and accepts on the tenant's host choosing the
	// password (ADR-23 R43, R59.4); the host was saved with the tenant.
	sessions := map[uint]*apiClient{}
	provision := func(tenant domain.Tenant, host, email string) {
		t.Helper()
		signedIn := fixture.Owner(t, app, kernelscope.TenantID(tenant.ID), host, email, password)
		// The accepting browser is the owner's first session: Defender
		// limits sign-in attempts, so it is kept rather than signing in again.
		sessions[tenant.ID] = &apiClient{t: t, router: app.MakeRoute(), cookies: signedIn.Cookies, token: signedIn.Token}
		ctx, release := fixture.Enter(t, kernelscope.TenantID(tenant.ID))
		defer release()
		owner, found, err := accounts.ByEmail(ctx, email)
		if err != nil || !found || !owner.Active {
			t.Fatalf("tenant %d owner %s: %+v %v %v", tenant.ID, email, owner, found, err)
		}
		ownerID := uint(owner.ID)
		ownerIDs[tenant.ID] = ownerID
		// Per-user state is the user's own (ADR-23 R59.9).
		ctx = kernelscope.WithActor(ctx, kernelscope.Actor{ID: owner.ID, Kind: kernelscope.User})
		key := "users"
		if tenant.ID == b.ID {
			key = "roles"
		}
		if err = preferences.Pin(ctx, ownerID, key); err != nil {
			t.Fatal(err)
		}
		if err = preferences.RecordVisit(ctx, ownerID, key, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	provision(a, "tenant-a.example.test", "owner-a@example.test")
	provision(b, "tenant-b.example.test", "owner-b@example.test")
	landlordPool, err := facades.Orm().DB()
	if err != nil {
		t.Fatal(err)
	}
	var leaked int
	if err = landlordPool.QueryRow("SELECT COUNT(*) FROM users WHERE email IN (?,?)", "owner-a@example.test", "owner-b@example.test").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("tenant users persisted in landlord users: count %d error %v", leaked, err)
	}
	assertTenantData := func(id uint, email string) {
		t.Helper()
		ctx, release := fixture.Enter(t, kernelscope.TenantID(id))
		defer release()
		ctx = kernelscope.WithActor(ctx, kernelscope.Actor{ID: kernelscope.ActorID(ownerIDs[id]), Kind: kernelscope.User})
		store, err := coredatabase.Scoped(ctx)
		if err != nil {
			t.Fatal(err)
		}

		key := "users"
		if id == b.ID {
			key = "roles"
		}
		pins, err := preferences.Pins(ctx, ownerIDs[id])
		if err != nil || len(pins) != 1 || pins[0] != key {
			t.Fatalf("tenant %d workspace pins leaked/disappeared: %+v %v", id, pins, err)
		}
		visits, err := preferences.RecentVisits(ctx, ownerIDs[id], 10)
		if err != nil || len(visits) != 1 || visits[0].AppKey != key {
			t.Fatalf("tenant %d workspace visits leaked/disappeared: %+v %v", id, visits, err)
		}
		for _, name := range []string{"member_users", "member_roles", "member_permissions", "member_role_user", "member_permission_role"} {
			rows, err := store.Table(name).Count()
			if err != nil || rows == 0 {
				t.Fatalf("tenant %d missing transferred %s: %v", id, name, err)
			}
			if name == "member_users" {
				var emails []string
				if err := store.Table(name).Pluck("email", &emails); err != nil || len(emails) != 1 || emails[0] != email {
					t.Fatalf("tenant identities leaked: %+v %v", emails, err)
				}
			}
		}
	}
	assertTenantData(a.ID, "owner-a@example.test")
	assertTenantData(b.ID, "owner-b@example.test")

	// A landlord login and a landlord selection never authenticate a tenant.
	admin.request("POST", "/api/admin/tenants/selection", "localhost", map[string]any{"tenant_id": a.ID}, 200)
	admin.request("GET", "/api/workspace", "localhost", nil, 409)
	admin.request("GET", "/api/me", "tenant-a.example.test", nil, 401)
	admin.request("GET", "/api/workspace", "tenant-a.example.test", nil, 401)
	admin.request("GET", "/api/workspace", "unknown.example.test", nil, 404)
	login := func(host, email string) *apiClient {
		t.Helper()
		client := &apiClient{t: t, router: app.MakeRoute(), cookies: map[string]*http.Cookie{}}
		client.request("GET", "/login", host, nil, 200)
		client.request("POST", "/api/login", host, map[string]any{"email": email, "password": password}, 200)
		client.request("GET", "/api/me", host, nil, 200)
		return client
	}
	tenantA, tenantB := sessions[a.ID], sessions[b.ID]
	tenantA.request("GET", "/api/me", "tenant-a.example.test", nil, 200)
	tenantB.request("GET", "/api/me", "tenant-b.example.test", nil, 200)
	tenantA.request("GET", "/api/me", "localhost", nil, 401)
	tenantA.request("GET", "/api/me", "tenant-b.example.test", nil, 401)
	tenantA.request("GET", "/api/admin/tenants", "tenant-a.example.test", nil, 401)
	// Core workspace preferences are declared tenant data. Exercise them through
	// their real HTTP endpoints so the transfer checks need only the installed
	// Core, Access and Tenancy modules.
	setTheme := func(client *apiClient, host, value string) {
		t.Helper()
		client.request("POST", "/workspace/theme", host, map[string]any{"theme": value}, 200)
	}
	checkTheme := func(client *apiClient, host, value string) {
		t.Helper()
		body := client.request("GET", "/workspace/settings", host, nil, 200)
		var result struct {
			Data struct{ Theme string }
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result.Data.Theme != value {
			t.Fatalf("tenant %s workspace theme = %q, want %q: %s", host, result.Data.Theme, value, body)
		}
	}
	setTheme(tenantA, "tenant-a.example.test", "dark")
	setTheme(tenantB, "tenant-b.example.test", "light")
	checkTheme(tenantA, "tenant-a.example.test", "dark")
	checkTheme(tenantB, "tenant-b.example.test", "light")
	admin.request("POST", fmt.Sprintf("/api/admin/tenants/%d/transfer", a.ID), "localhost", map[string]any{"connection": "tenant"}, 204)
	assertTenantData(a.ID, "owner-a@example.test")
	assertTenantData(b.ID, "owner-b@example.test")
	tenantA = login("tenant-a.example.test", "owner-a@example.test")
	checkTheme(tenantA, "tenant-a.example.test", "dark")
	// Keep both stored values nondefault: losing a row must not satisfy a
	// later assertion by falling back to the default system theme.
	setTheme(tenantA, "tenant-a.example.test", "light")
	checkTheme(tenantA, "tenant-a.example.test", "light")
	checkTheme(tenantB, "tenant-b.example.test", "light")
	setTheme(tenantB, "tenant-b.example.test", "dark")
	checkTheme(tenantA, "tenant-a.example.test", "light")
	checkTheme(tenantB, "tenant-b.example.test", "dark")
	// Explicit owner role grants and password hashes move with the tenant.
	profile := tenantA.request("GET", "/api/me", "tenant-a.example.test", nil, 200)
	if !strings.Contains(string(profile), "owner-a@example.test") {
		t.Fatal("tenant identity disappeared after transfer")
	}
	admin.request("POST", fmt.Sprintf("/api/admin/tenants/%d/transfer", b.ID), "localhost", map[string]any{"connection": "tenant"}, 409)
	admin.request("POST", fmt.Sprintf("/api/admin/tenants/%d/transfer", a.ID), "localhost", map[string]any{"connection": "tenant_alias"}, 409)
	if err := app.MakeArtisan().Call(fmt.Sprintf("tenant:transfer --tenant %d --connection sqlite", a.ID)); err != nil {
		t.Fatal(err)
	}
	assertTenantData(a.ID, "owner-a@example.test")
	assertTenantData(b.ID, "owner-b@example.test")
	tenantA = login("tenant-a.example.test", "owner-a@example.test")
	checkTheme(tenantA, "tenant-a.example.test", "light")
	checkTheme(tenantB, "tenant-b.example.test", "dark")
	// A tenant password change renews the current session and revokes the
	// user's other sessions in that tenant; the other tenant is untouched.
	otherDevice := login("tenant-a.example.test", "owner-a@example.test")
	changed := "Changed-tenant-pass-9"
	beforeToken := tenantA.token
	tenantA.request("POST", "/account/password", "tenant-a.example.test", map[string]any{"current_password": password, "password": changed, "password_confirmation": changed}, 200)
	tenantA.request("GET", "/api/me", "tenant-a.example.test", nil, 200)
	if tenantA.token == beforeToken {
		t.Fatal("tenant password change did not rotate the CSRF token")
	}
	otherDevice.request("GET", "/api/me", "tenant-a.example.test", nil, 401)
	tenantB.request("GET", "/api/me", "tenant-b.example.test", nil, 200)
	tenantA.request("POST", "/account/password", "tenant-a.example.test", map[string]any{"current_password": changed, "password": password, "password_confirmation": password}, 200)
	tenantA.request("GET", "/api/me", "tenant-a.example.test", nil, 200)
	admin.request("POST", fmt.Sprintf("/api/admin/tenants/%d/domains", b.ID), "localhost", map[string]any{"host": "tenant-a.example.test"}, 409)
	admin.request("POST", fmt.Sprintf("/api/admin/tenants/%d/domains", b.ID), "localhost", map[string]any{"host": "localhost"}, 422)
	expired := time.Now().UTC().Add(-time.Hour)
	input := usecases.TenantInput{Name: a.Name, Slug: a.Slug, LicenseStatus: domain.LicenseActive, LicenseEndsAt: &expired}
	if err = administration.Update(context.Background(), a.ID, input); err != nil {
		t.Fatal(err)
	}
	tenantA.request("GET", "/login", "tenant-a.example.test", nil, 403)
	input.LicenseEndsAt = nil
	if err = administration.SaveTier(context.Background(), usecases.TierInput{Code: "tenant", Name: "Tenant", Active: true}); err != nil {
		t.Fatal(err)
	}
	input.TierCode = "tenant"
	if err = administration.Update(context.Background(), a.ID, input); err != nil {
		t.Fatal(err)
	}
	if err = administration.SaveTier(context.Background(), usecases.TierInput{Code: "tenant", Name: "Tenant", Active: false}); err != nil {
		t.Fatal(err)
	}
	tenantA.request("GET", "/api/me", "tenant-a.example.test", nil, 403)
	if err = administration.SaveTier(context.Background(), usecases.TierInput{Code: "tenant", Name: "Tenant", Active: true}); err != nil {
		t.Fatal(err)
	}
	if err = administration.Archive(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	tenantA.request("GET", "/login", "tenant-a.example.test", nil, 403)
	if err = administration.Restore(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	tenantA.request("GET", "/login", "tenant-a.example.test", nil, 403)
	admin.request("PATCH", fmt.Sprintf("/api/admin/tenants/%d/status", a.ID), "localhost", map[string]any{"status": "active"}, 204)
	assertTenantData(a.ID, "owner-a@example.test")
	assertTenantData(b.ID, "owner-b@example.test")
	tenantA = login("tenant-a.example.test", "owner-a@example.test")
	checkTheme(tenantA, "tenant-a.example.test", "light")
	if config.GetString("database.default") != "sqlite" {
		t.Fatal("tenant transfer changed process-wide auth database")
	}
	profile = admin.request("GET", "/api/me", "localhost", nil, 200)
	if !strings.Contains(string(profile), "tenant-admin@example.test") {
		t.Fatal("landlord identity changed after tenant transfers")
	}
}
