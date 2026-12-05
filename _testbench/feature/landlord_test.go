package feature_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/gorazana/core/http/featuretest"
	"github.com/gorazana/core/http/inertiatest"
	"image"
	pngcodec "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"app/tests/packages/tenancy/feature/fixture"
	"github.com/gorazana/core/facades"
)

// Goravel caches process-global services. A subprocess gives this independent
// browser scenario its own application even when the existing API scenario runs.
func TestLandlordBrowserAdministration(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	const marker = "STARTER_LANDLORD_BROWSER_TEST"
	if os.Getenv(marker) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		command := exec.Command(executable, "-test.run=^TestLandlordBrowserAdministration$", "-test.v")
		// Isolated tenant databases live in a throwaway folder for this run.
		command.Env = append(os.Environ(), marker+"=1", "TENANT_DATABASE_DIRECTORY="+t.TempDir())
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("isolated landlord browser test failed: %v\n%s", err, output)
		}
		return
	}
	config := facades.Config()
	directory := t.TempDir()
	password := "Landlord-test-password-349!"
	settings := map[string]any{
		"labels.product": "", "database.default": "sqlite", "database.connections.sqlite.database": filepath.Join(directory, "landlord.sqlite"),
		"session.default": "file", "session.files": filepath.Join(directory, "sessions"), "session.gc_interval": -1,
		"hashing.bcrypt.rounds": 4, "AUTH_SEED_EMAIL": "landlord-ui@example.test", "AUTH_SEED_PASSWORD": password, "AUTH_SEED_NAME": "Landlord administrator",
		"TENANT_SHARED_CONNECTION": "sqlite", "TENANT_LOCK_DIRECTORY": filepath.Join(directory, "locks"),
		// This test covers moves within the request; background moves are
		// covered by tests/feature/transfers.
		"TENANT_BACKGROUND_TRANSFERS": false,
		"TENANT_LANDLORD_DOMAINS":     "localhost", "APP_HOST": "localhost", "APP_URL": "http://localhost", "app.env": "testing", "app.debug": false, "http.host": "localhost", "http.url": "http://localhost",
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
	router, synthetic := fixture.LandlordRoute(t, app, "landlord-ui@example.test")
	client := &apiClient{t: t, router: router, cookies: map[string]*http.Cookie{}}
	// Removed technical URLs must not remain browser-accessible aliases.
	for _, retired := range []string{"/admin/tenancy/tiers", "/api/tenants", "/api/tenant", "/api/auth/me"} {
		client.request("GET", retired, "localhost", nil, 404)
		client.landlordBrowser("GET", retired, "localhost", nil, 404)
	}
	if !synthetic {
		client.request("GET", "/login", "localhost", nil, 200)
		client.request("POST", "/api/login", "localhost", map[string]any{"email": "landlord-ui@example.test", "password": password}, 200)
	}
	page := func(path string) string {
		t.Helper()
		body, _ := client.landlordBrowser("GET", path, "localhost", nil, 200)
		if strings.Contains(body, "data-page=") {
			props := tenantPageProps(t, body)
			shell := props["shell"].(map[string]any)
			if shell["realm"] != "platform" || shell["active"] != "tenancy" {
				t.Fatal("wrong Tenants workspace", shell)
			}
		} else if !strings.Contains(body, `data-ws-realm="platform"`) || !strings.Contains(body, `class="ui-ws-space-name">Tenants`) {
			t.Fatalf("%s did not render the platform Tenants workspace: %s", path, body)
		}
		return body
	}
	post := func(path string, fields url.Values) http.Header {
		t.Helper()
		fields.Set("_token", client.token)
		_, header := client.landlordBrowser("POST", path, "localhost", fields, 303)
		return header
	}
	for _, path := range []string{"/admin/tenants", "/admin/tenants/create", "/admin/tiers", "/admin/tiers?new=1"} {
		page(path)
	}
	if drawer := tenantPageProps(t, page("/admin/tenants/create"))["drawer"].(map[string]any); drawer["action"] != "/admin/tenants" || drawer["close_url"] != "/admin/tenants" || drawer["creating"] != true {
		t.Fatal("create did not open the tenant drawer over the directory")
	}
	// Native forms must actually enforce CSRF, without a JSON-only test helper.
	client.landlordBrowser("POST", "/admin/tenants", "localhost", url.Values{"name": {"No CSRF"}, "slug": {"no-csrf"}, "license_status": {"active"}}, 419)
	valid := url.Values{"name": {"First tenant"}, "slug": {"first-tenant"}, "license_status": {"active"}}
	header := post("/admin/tenants", valid)
	path := header.Get("Location")
	if !strings.HasPrefix(path, "/admin/tenants/") {
		t.Fatalf("tenant create did not redirect to record: %q", path)
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(path, "/admin/tenants/"), 10, 64)
	if err != nil || id == 0 {
		t.Fatalf("invalid tenant redirect %q: %s", path, page("/admin/tenants/create"))
	}
	if tenantPageProps(t, page(path))["path"] != path {
		t.Fatal("record props missing path")
	}
	page(path + "/edit")
	// A blank identifier is derived from the name; an unknown database is refused.
	derived := post("/admin/tenants", url.Values{"name": {"École Saint-Exupéry"}, "license_status": {"active"}, "storage": {"shared"}}).Get("Location")
	if !strings.HasPrefix(derived, "/admin/tenants/") || !strings.Contains(page(derived), "ecole-saint-exupery") {
		t.Fatalf("identifier was not derived from the name: %q", derived)
	}
	post("/admin/tenants", url.Values{"name": {"Elsewhere"}, "license_status": {"active"}, "storage": {"not-configured"}})
	if refused := page("/admin/tenants/create"); !strings.Contains(refused, "Choose shared or isolated storage.") || tenantPageProps(t, refused)["errors"].(map[string]any)["storage"] == nil {
		t.Fatal("an unconfigured database choice was not refused")
	}
	// Safe entered values survive a failed native POST. Unrecognized password
	// fields never become flashed tenant form data.
	post("/admin/tenants", url.Values{"name": {"Tenant <east>"}, "slug": {"bad slug"}, "license_status": {"active"}, "password": {"NEVER-FLASH-THIS-PASSWORD"}})
	invalid := page("/admin/tenants/create")
	invalidProps := tenantPageProps(t, invalid)
	if invalidProps["old"].(map[string]any)["name"] != "Tenant <east>" || invalidProps["errors"].(map[string]any)["slug"] == nil || strings.Contains(invalid, "NEVER-FLASH-THIS-PASSWORD") {
		t.Fatalf("invalid create lost safe values/errors or exposed password: %s", invalid)
	}
	post(path, url.Values{"name": {"Renamed tenant"}, "slug": {"first-tenant"}, "license_status": {"active"}, "license_starts_at": {""}, "license_ends_at": {""}})
	if !strings.Contains(page(path), "Renamed tenant") {
		t.Fatal("native update did not persist tenant name")
	}
	// Tier catalogue routes render native add and edit forms, without pricing.
	// A submitted code is ignored; subsequent requests use the generated code.
	post("/admin/tiers", url.Values{"code": {"standard"}, "name": {"Standard"}, "description": {"Tenant licence group"}, "active": {"1"}})
	tierRows := tenantPageProps(t, page("/admin/tiers?q=Standard"))["rows"].([]any)
	if len(tierRows) != 1 || tierRows[0].(map[string]any)["name"] != "Standard" {
		t.Fatalf("created tier rows = %v", tierRows)
	}
	tierCode, _ := tierRows[0].(map[string]any)["code"].(string)
	if tierCode == "" || tierCode == "standard" {
		t.Fatalf("tier creation did not generate a code independent of the submitted code: %q", tierCode)
	}
	tierURL := "/admin/tiers/" + url.PathEscape(tierCode)
	tierEditURL := "/admin/tiers?edit=" + url.QueryEscape(tierCode)
	tiers := page(tierEditURL)
	// Tiers & plans links to the per-tier pages of the installed apps the operator may open.
	related := map[string]bool{}
	for _, link := range tenantPageProps(t, tiers)["related"].([]any) {
		related[link.(map[string]any)["href"].(string)] = true
	}
	for href, owner := range map[string]string{"/admin/licensing/tiers": "licensing", "/admin/billing/plans": "billing"} {
		if related[href] != featuretest.ModuleInstalled(app, owner) {
			t.Fatalf("tiers related links = %v (%s installed: %v)", tenantPageProps(t, tiers)["related"], owner, featuretest.ModuleInstalled(app, owner))
		}
	}
	if tenantPageProps(t, tiers)["drawer"].(map[string]any)["form"].(map[string]any)["name"] != "Standard" || tenantPageProps(t, tiers)["drawer"].(map[string]any)["action"] != tierURL {
		t.Fatal("tier edit form did not load saved catalogue record")
	}
	// Invalid edits must reopen the same drawer, preserving safe values and errors.
	tierBack := post(tierURL, url.Values{"name": {""}, "description": {"Keep this description"}, "active": {"1"}}).Get("Location")
	if tierBack != tierEditURL {
		t.Fatalf("invalid tier edit redirect = %q", tierBack)
	}
	tierErrors := tenantPageProps(t, page(tierBack))
	if tierErrors["drawer"].(map[string]any)["action"] != tierURL || tierErrors["errors"].(map[string]any)["name"] == nil || tierErrors["old"].(map[string]any)["description"] != "Keep this description" {
		t.Fatal("invalid tier edit lost its drawer, validation errors or entered values")
	}
	if createBack := post("/admin/tiers", url.Values{"code": {"new-tier"}, "name": {""}}).Get("Location"); createBack != "/admin/tiers?new=1" {
		t.Fatalf("invalid tier create redirect changed: %q", createBack)
	}
	page("/admin/tiers?new=1")
	post(tierURL, url.Values{"name": {"Standard tenant"}, "description": {"Updated catalogue description"}, "active": {"1"}})
	if !strings.Contains(page("/admin/tiers"), "Standard tenant") {
		t.Fatal("tier update was not saved")
	}
	// Domain association also establishes the request realm. Even a central
	// authenticated client cannot use the landlord page from a tenant host.
	if location := post(path+"/domains", url.Values{"host": {"tenant-ui.example.test"}}).Get("Location"); location != path+"?tab=domains" {
		t.Fatalf("domain change returned to %q, want its own tab", location)
	}
	client.landlordBrowser("GET", "/admin/tenants", "tenant-ui.example.test", nil, 404)
	// Each tab opens its own section; unknown tabs fall back to the overview.
	if tabbed := page(path + "?tab=domains"); tenantPageProps(t, tabbed)["tab"] != "domains" {
		t.Fatal("the domains tab did not open on its own")
	}
	if tenantPageProps(t, page(path+"?tab=nope"))["tab"] != "overview" {
		t.Fatal("an unknown tab did not fall back to the overview")
	}
	// The optional profile is validated, saved after creation and shown on the overview.
	if location := post(path+"/profile", url.Values{"email": {"not-an-email"}, "city": {"Bamenda"}}).Get("Location"); location != path+"?tab=profile" {
		t.Fatalf("profile save returned to %q", location)
	}
	if invalidProfile := page(path + "?tab=profile"); !strings.Contains(invalidProfile, "Enter a valid email address.") || tenantPageProps(t, invalidProfile)["old"].(map[string]any)["city"] != "Bamenda" {
		t.Fatal("invalid profile lost its errors or entered values")
	}
	post(path+"/profile", url.Values{"contact": {"Ada Nkemelu"}, "phone": {"+237 677 000 000"}, "email": {"office@example.test"}, "website": {"tenant.example.test"}, "city": {"Bamenda"}, "country": {"Cameroon"}})
	if overview := page(path); !strings.Contains(overview, "Ada Nkemelu") || !strings.Contains(overview, "https://tenant.example.test") || !strings.Contains(overview, "Bamenda") {
		t.Fatal("saved profile details were not shown on the overview")
	}
	// Logos accept sniffed raster images only and are served to operators.
	var encoded bytes.Buffer
	if err := pngcodec.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	png := encoded.Bytes()
	client.landlordUpload(path+"/logo", "logo", "logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	if !strings.Contains(page(path+"?tab=profile"), "Use a PNG or JPEG image.") {
		t.Fatal("an SVG logo was not refused")
	}
	client.landlordBrowser("GET", path+"/logo", "localhost", nil, 404)
	// SEC-017: the stored logo is re-encoded; appended data does not survive.
	client.landlordUpload(path+"/logo", "logo", "logo.png", append(append([]byte{}, png...), []byte("TRAILING-LOGO-PAYLOAD")...))
	if body, header := client.landlordBrowser("GET", path+"/logo", "localhost", nil, 200); header.Get("Content-Type") != "image/png" || !strings.HasPrefix(body, "\x89PNG") || header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || strings.Contains(body, "TRAILING-LOGO-PAYLOAD") {
		t.Fatalf("logo served as %q", header.Get("Content-Type"))
	}
	if !strings.HasPrefix(tenantPageProps(t, page(path))["logo_url"].(string), path+"/logo?v=") {
		t.Fatal("the record hero did not show the uploaded logo")
	}
	// W4-AUTH: the tenant host's sign-in page names its tenant and shows the
	// logo, served on that host only; central sign-in names no tenant.
	guest := &apiClient{t: t, router: app.MakeRoute(), cookies: map[string]*http.Cookie{}}
	hostTenant := func(host string) map[string]any {
		t.Helper()
		body, _ := guest.landlordBrowser("GET", "/login", host, nil, 200)
		match := regexp.MustCompile(`(?s)<script[^>]*data-page="app"[^>]*>(.*?)</script>`).FindStringSubmatch(body)
		var login struct {
			Props struct {
				HostTenant map[string]any `json:"host_tenant"`
			} `json:"props"`
		}
		if len(match) != 2 || json.Unmarshal([]byte(match[1]), &login) != nil {
			t.Fatalf("%s sign-in is not an Inertia page", host)
		}
		return login.Props.HostTenant
	}
	logoURL := strings.Replace(tenantPageProps(t, page(path))["logo_url"].(string), path+"/logo", "/tenant-logo", 1)
	if !synthetic {
		identity := hostTenant("tenant-ui.example.test")
		if identity["name"] != "Renamed tenant" || identity["logoUrl"] != logoURL {
			t.Fatalf("tenant sign-in identity = %v", identity)
		}
	}
	// Only the current versioned URL may be cached; others revalidate.
	if _, header := guest.landlordBrowser("GET", logoURL, "tenant-ui.example.test", nil, 200); header.Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("versioned host logo Cache-Control = %q", header.Get("Cache-Control"))
	}
	for _, stale := range []string{"/tenant-logo?v=1", "/tenant-logo"} {
		if _, header := guest.landlordBrowser("GET", stale, "tenant-ui.example.test", nil, 200); header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s Cache-Control = %q", stale, header.Get("Cache-Control"))
		}
	}
	if !synthetic {
		if identity := hostTenant("localhost"); identity != nil {
			t.Fatalf("central sign-in named a tenant: %v", identity)
		}
	}
	if body, header := guest.landlordBrowser("GET", "/tenant-logo", "tenant-ui.example.test", nil, 200); header.Get("Content-Type") != "image/png" || !strings.HasPrefix(body, "\x89PNG") || header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Fatalf("host logo served as %q", header.Get("Content-Type"))
	}
	guest.landlordBrowser("GET", "/tenant-logo", "localhost", nil, 404)
	post(path+"/logo/remove", url.Values{})
	client.landlordBrowser("GET", path+"/logo", "localhost", nil, 404)
	guest.landlordBrowser("GET", "/tenant-logo", "tenant-ui.example.test", nil, 404)
	if !synthetic {
		if identity := hostTenant("tenant-ui.example.test"); identity["name"] != "Renamed tenant" || identity["logoUrl"] != nil {
			t.Fatalf("tenant sign-in kept a removed logo: %v", identity)
		}
	}
	// PWD-01: owner validation keeps only name/email; the operator never
	// chooses the owner's password (one sent anyway is ignored). The real
	// routed provisioning call creates a separate tenant account with a
	// generated temporary password, shown once on the people tab.
	people := path + "?tab=people"
	post(path+"/owner", url.Values{"owner_name": {"Tenant owner"}, "owner_email": {"not-an-address"}, "owner_password": {"Owner-never-flash-123!"}, "owner_password_confirmation": {"mismatch"}})
	ownerForm := page(people)
	ownerErrors := tenantPageProps(t, ownerForm)["errors"].(map[string]any)
	if !strings.Contains(ownerForm, "not-an-address") || ownerErrors["owner_email"] == nil || ownerErrors["owner_password_confirmation"] != nil || strings.Contains(ownerForm, "Owner-never-flash-123!") {
		t.Fatal("owner form did not retain only safe values and inline errors")
	}
	if props := tenantPageProps(t, ownerForm); props["owner"] != nil || props["one_time_reveal"] != nil || props["can"].(map[string]any)["provision_owner"] != true {
		t.Fatalf("a tenant without an owner = %v %v", props["owner"], props["one_time_reveal"])
	}
	post(path+"/owner", url.Values{"owner_name": {"Tenant owner"}, "owner_email": {"owner@example.test"}, "owner_password": {"Operator-chosen-123!"}, "owner_password_confirmation": {"Operator-chosen-123!"}})
	created := page(people)
	createdProps := tenantPageProps(t, created)
	reveal, _ := createdProps["one_time_reveal"].(map[string]any)
	temporary, _ := reveal["value"].(string)
	owner, _ := createdProps["owner"].(map[string]any)
	if !renderedNotice(createdProps, "The ", " owner account was created with a temporary password.") || temporary == "" || (!synthetic && len(temporary) != 16) || reveal["email"] != "owner@example.test" || owner["password_change_required"] != true {
		t.Fatalf("native owner route did not provision owner: %v %v", reveal, owner)
	}
	if again := tenantPageProps(t, page(people)); again["one_time_reveal"] != nil || again["owner"] == nil {
		t.Fatal("the temporary password was shown twice")
	}
	// The owner signs in on the tenant host with the temporary password and
	// is held on the change page until they choose their own.
	ownerBrowser := &apiClient{t: t, router: app.MakeRoute(), cookies: map[string]*http.Cookie{}}
	tenantHost := "tenant-ui.example.test"
	t.Run("DefenderOwnerPasswordChange", func(t *testing.T) {
		if synthetic {
			t.Skip("Defender's password authentication is tested only with the access module installed")
		}
		ownerBrowser.request("GET", "/login", tenantHost, nil, 200)
		ownerBrowser.request("POST", "/api/login", tenantHost, map[string]any{"email": "owner@example.test", "password": "Operator-chosen-123!"}, 401)
		ownerBrowser.request("POST", "/api/login", tenantHost, map[string]any{"email": "owner@example.test", "password": temporary}, 200)
		if held := string(ownerBrowser.request("GET", "/api/me", tenantHost, nil, 403)); !strings.Contains(held, "password_change_required") {
			t.Fatalf("held JSON = %s", held)
		}
		if _, header := ownerBrowser.landlordBrowser("GET", "/dashboard", tenantHost, nil, 303); header.Get("Location") != "/password/change" {
			t.Fatalf("held page went to %q", header.Get("Location"))
		}
		ownerBrowser.landlordBrowser("GET", "/password/change", tenantHost, nil, 200)
		ownerBrowser.request("POST", "/api/password/change", tenantHost, map[string]any{"password": temporary, "password_confirmation": temporary}, 422)
		ownerBrowser.request("POST", "/api/password/change", tenantHost, map[string]any{"password": "Owner-chosen-456!", "password_confirmation": "Owner-chosen-456!"}, 200)
		ownerBrowser.request("GET", "/api/me", tenantHost, nil, 200)
		if props := tenantPageProps(t, page(people)); props["owner"].(map[string]any)["password_change_required"] != false {
			t.Fatal("the owner is still marked to change their password")
		}
	})
	// Lost password: the operator resets it. The owner is signed out
	// everywhere, the new temporary password is shown once, and the owner is
	// held again at next sign-in.
	post(path+"/owner/password", url.Values{})
	resetProps := tenantPageProps(t, page(people))
	resetReveal, _ := resetProps["one_time_reveal"].(map[string]any)
	resetTemporary, _ := resetReveal["value"].(string)
	if resetTemporary == "" || (!synthetic && len(resetTemporary) != 16) || resetTemporary == temporary || resetProps["owner"].(map[string]any)["password_change_required"] != true {
		t.Fatalf("owner reset = %v", resetReveal)
	}
	t.Run("DefenderOwnerSessionRevocation", func(t *testing.T) {
		if synthetic {
			t.Skip("Defender's session revocation is tested only with the access module installed")
		}
		ownerBrowser.request("GET", "/api/me", tenantHost, nil, 401)
		ownerBrowser.request("GET", "/login", tenantHost, nil, 200)
		ownerBrowser.request("POST", "/api/login", tenantHost, map[string]any{"email": "owner@example.test", "password": resetTemporary}, 200)
		ownerBrowser.request("GET", "/api/me", tenantHost, nil, 403)
		// The landlord operator's own account is never held by a tenant flag.
		client.request("GET", "/api/me", "localhost", nil, 200)
	})
	pool, err := facades.Orm().DB()
	if err != nil {
		t.Fatal(err)
	}
	if !synthetic {
		var leaked int
		if err = pool.QueryRow("SELECT COUNT(*) FROM users WHERE email = ?", "owner@example.test").Scan(&leaked); err != nil || leaked != 0 {
			t.Fatalf("tenant owner leaked into landlord users: %d %v", leaked, err)
		}
	}
	status := func(want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow("SELECT status FROM tenants WHERE id = ?", id).Scan(&got); err != nil || got != want {
			t.Fatalf("tenant status %q, want %q: %v", got, want, err)
		}
	}
	// Consent is checked by the server, so skipping the browser dialog cannot
	// archive data. Restoring is recoverable and deliberately leaves it suspended.
	post(path+"/archive", url.Values{})
	status("active")
	missingConfirm := page(path)
	if tenantPageProps(t, missingConfirm)["errors"].(map[string]any)["archive_confirm"] == nil || !strings.Contains(missingConfirm, "Confirm that you understand this change") {
		t.Fatal("missing archive confirmation did not return field feedback")
	}
	post(path+"/archive", url.Values{"confirm": {"1"}})
	status("archived")
	archived := page(path)
	if tenantPageProps(t, archived)["archived"] != true || tenantPageProps(t, archived)["editable"] != false {
		t.Fatal("archived detail did not offer restore-only lifecycle")
	}
	post(path+"/restore", url.Values{})
	status("suspended")
	if restored := tenantPageProps(t, page(path)); !renderedNotice(restored, "The ", " was restored. Access remains suspended until you activate it.") {
		t.Fatalf("restore did not confirm its suspended state: %v", restored["notice"])
	}
	post(path+"/status", url.Values{"status": {"active"}})
	status("active")
	// Storage transfer also rejects a missing explicit confirmation before touching
	// connections; use the currently configured shared target to keep this native
	// controller test independent of external provisioning.
	post(path+"/transfer", url.Values{"destination": {"new"}})
	transferPage := page(path + "?tab=database")
	if tenantPageProps(t, transferPage)["errors"].(map[string]any)["transfer_confirm"] == nil || !strings.Contains(transferPage, "Confirm that you understand this change") {
		t.Fatal("transfer confirmation was not enforced")
	}
	if tenantPageProps(t, transferPage)["database"].(map[string]any)["destination"] != "new" || tenantPageProps(t, transferPage)["isolated"] != false || strings.Contains(transferPage, "tdb_") {
		t.Fatal("a shared tenant was not offered just a new isolated database")
	}
	// Shared → isolated: a new database named by a random ID is created for the
	// tenant (its owner account moves with it). Isolated → shared deletes it.
	databases := os.Getenv("TENANT_DATABASE_DIRECTORY")
	recorded := func() []string {
		t.Helper()
		rows, err := pool.Query("SELECT id FROM tenant_databases ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		return ids
	}
	before := len(recorded())
	post(path+"/transfer", url.Values{"destination": {"new"}, "confirm": {"1"}})
	ids := recorded()
	if len(ids) != before+1 {
		t.Fatalf("no isolated database was recorded: %v", ids)
	}
	var databaseID string
	if err := pool.QueryRow("SELECT d.id FROM tenant_databases d JOIN tenants t ON t.connection = d.connection WHERE t.id = ?", id).Scan(&databaseID); err != nil {
		t.Fatalf("the tenant does not use its new database: %v", err)
	}
	file := filepath.Join(databases, databaseID+".sqlite")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("isolated database file %s: %v", file, err)
	}
	isolated := page(path + "?tab=database")
	if !strings.Contains(isolated, "moved to its own isolated database (ID "+databaseID[:8]+")") || tenantPageProps(t, isolated)["isolated"] != true || !strings.Contains(isolated, databaseID) || tenantPageProps(t, isolated)["database"].(map[string]any)["destination"] != "shared" {
		t.Fatal("the database tab did not show the isolated database and its ID")
	}
	if strings.Contains(page("/admin/tenants"), databaseID) || strings.Contains(page(path), "tdb_") {
		t.Fatal("database identifiers leaked outside the database tab")
	}
	post(path+"/transfer", url.Values{"destination": {"shared"}, "confirm": {"1"}})
	if shared := page(path + "?tab=database"); !strings.Contains(shared, "moved to the shared database") || tenantPageProps(t, shared)["isolated"] != false {
		t.Fatal("the tenant was not moved back to the shared database")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) || len(recorded()) != before {
		t.Fatalf("the released isolated database was not deleted: %v %v", err, recorded())
	}
	// A tenant created as isolated starts in its own new database.
	isolatedTenant := post("/admin/tenants", url.Values{"name": {"Isolated Academy"}, "license_status": {"active"}, "storage": {"isolated"}}).Get("Location")
	if body := page(isolatedTenant + "?tab=database"); !strings.Contains(body, "created with its own isolated database") || tenantPageProps(t, body)["isolated"] != true || len(recorded()) != before+1 {
		t.Fatal("an isolated tenant did not start in its own database")
	}
	// Confirm the read fixture still identifies the same record after browser writes.
	response := decodeTenant(t, client.request("GET", fmt.Sprintf("/api/admin/tenants/%d", id), "localhost", nil, 200))
	if response.Name != "Renamed tenant" {
		t.Fatal("browser writes changed a different tenant")
	}
}

// landlordUpload posts one file as a browser multipart form and expects the
// native redirect back to the page.
func (c *apiClient) landlordUpload(path, field, name string, data []byte) {
	c.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("_token", c.token); err != nil {
		c.t.Fatal(err)
	}
	part, err := form.CreateFormFile(field, name)
	if err == nil {
		_, err = part.Write(data)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		c.t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "http://localhost"+path, &body)
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Content-Type", form.FormDataContentType())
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
	if response.StatusCode != http.StatusSeeOther {
		failure, _ := io.ReadAll(response.Body)
		c.t.Fatalf("upload %s: status %d; %s", path, response.StatusCode, failure)
	}
}

// landlordBrowser sends genuine browser form encodings and retains the existing
// apiClient's session cookies and rotated CSRF token across native redirects.
func (c *apiClient) landlordBrowser(method, path, host string, fields url.Values, want int) (string, http.Header) {
	c.t.Helper()
	var input []byte
	if fields != nil {
		input = []byte(fields.Encode())
	}
	request := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader(input))
	request.Header.Set("Accept", "text/html")
	if fields != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	body, err := io.ReadAll(response.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if response.StatusCode != want {
		c.t.Fatalf("native %s %s host=%s: status %d want %d; %s", method, path, host, response.StatusCode, want, body)
	}
	return string(body), response.Header.Clone()
}

// Inspect actual root-page props without relaxing browser route/status/security checks.
// renderedNotice checks the one-time flash notice in page props, not the HTML:
// every page also carries the raw tenancy catalogue (i18n), so whole catalogue
// sentences appear in any page body. The message must be interpolated (the
// configured label, whatever it is, replaces {tenantLabel}).
func renderedNotice(props map[string]any, prefix, suffix string) bool {
	notice, _ := props["notice"].(map[string]any)
	message, _ := notice["message"].(string)
	return strings.HasPrefix(message, prefix) && strings.HasSuffix(message, suffix) && len(message) > len(prefix)+len(suffix) && !strings.ContainsAny(message, "{}")
}

func tenantPageProps(t *testing.T, body string) map[string]any {
	t.Helper()
	match := regexp.MustCompile(`(?s)<script[^>]*data-page="app"[^>]*>(.*?)</script>`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("expected Inertia page")
	}
	var page struct {
		Component string         `json:"component"`
		Props     map[string]any `json:"props"`
	}
	if err := json.Unmarshal([]byte(match[1]), &page); err != nil {
		t.Fatal(err)
	}
	if page.Component != "tenancy/landlord/Tenants" && page.Component != "tenancy/landlord/Tenant" && page.Component != "tenancy/landlord/Tiers" {
		t.Fatalf("unexpected component %s", page.Component)
	}
	inertiatest.AssertSafeProps(t, page.Component, page.Props)
	return page.Props
}
