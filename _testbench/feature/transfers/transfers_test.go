package transfers_test

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"app/bootstrap"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	"github.com/gorazana/tenancy/providers"
	"github.com/gorazana/tenancy/usecases"
)

const password = "Synthetic-transfer-fixture-618!"

// PERF-003: a move started from the tenant page runs as a background job,
// outside the request and its deadline, and completes when a worker runs it.
func TestMoveStartedFromThePageRunsAsAJob(t *testing.T) {
	config := facades.Config()
	directory := t.TempDir()
	for key, value := range map[string]any{
		"labels.product": "", "database.default": "sqlite", "database.connections.sqlite.database": filepath.Join(directory, "landlord.sqlite"),
		"session.default": "file", "session.files": filepath.Join(directory, "sessions"), "session.gc_interval": -1,
		"hashing.bcrypt.rounds": 4, "AUTH_SEED_EMAIL": "platform@example.test", "AUTH_SEED_PASSWORD": password, "AUTH_SEED_NAME": "Platform operator",
		"TENANT_SHARED_CONNECTION": "sqlite", "TENANT_LOCK_DIRECTORY": filepath.Join(directory, "locks"), "TENANT_DATABASE_DIRECTORY": filepath.Join(directory, "tenants"),
		"filesystems.disks.local.root": filepath.Join(directory, "disk"), "DOCUMENTATION_BACKGROUND": false,
		"http.request_timeout": 1,
	} {
		previous := config.Get(key)
		config.Add(key, value)
		t.Cleanup(func() { config.Add(key, previous) })
	}
	app := bootstrap.Boot()
	for _, command := range []string{"migrate", "db:seed"} {
		if err := app.MakeArtisan().Call(command); err != nil {
			t.Fatal(command, err)
		}
	}
	platform := featuretest.New(t, app.MakeRoute(), "localhost")
	platform.Login("platform@example.test", password)
	// The one-second deadline exercises enqueueing a move, not schema setup.
	// Provision through the same real use case outside that HTTP deadline.
	operator := featuretest.ID(platform.JSON("GET", "/api/me", nil, 200)["data"])
	if operator == 0 {
		t.Fatal("missing fixture operator")
	}
	manage, err := facades.Resolve[*usecases.Manage](providers.ManageBinding)
	if err != nil {
		t.Fatal(err)
	}
	created, err := manage.Create(t.Context(), "Northwind", "northwind", operator)
	if err != nil {
		t.Fatal(err)
	}
	tenant := created.ID
	if err := app.MakeArtisan().Call(fmt.Sprintf("tenant:migrate --tenant=%d", tenant)); err != nil {
		t.Fatal(err)
	}
	pool, err := app.MakeOrm().DB()
	if err != nil {
		t.Fatal(err)
	}
	connection := func() string {
		var c string
		if err := pool.QueryRow("SELECT connection FROM tenants WHERE id = ?", tenant).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	form := func(values url.Values) *strings.Reader { return strings.NewReader(values.Encode()) }
	path := fmt.Sprintf("/admin/tenants/%d/transfer", tenant)
	// An unknown destination is refused before anything is queued.
	platform.Send("POST", path, form(url.Values{"destination": {"elsewhere"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	platform.Send("POST", path, form(url.Values{"destination": {"new"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	// The same request again does not queue a second move.
	platform.Send("POST", path, form(url.Values{"destination": {"new"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	var queued int
	if err := pool.QueryRow("SELECT COUNT(*) FROM job_executions WHERE type = 'tenancy.database_transfer' AND state = 'queued'").Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued moves = %d, %v", queued, err)
	}
	if c := connection(); c != "sqlite" {
		t.Fatalf("the request moved the tenant itself: %s", c)
	}
	page := platform.Page(fmt.Sprintf("/admin/tenants/%d?tab=database", tenant))
	shell, _ := page.Props["shell"].(map[string]any)
	if status, _ := shell["status"].(string); !strings.HasPrefix(status, "The move has started") {
		t.Fatalf("notice = %q", status)
	}

	// A worker runs it outside any request.
	if err := app.MakeArtisan().Call("jobs:work --once"); err != nil {
		t.Fatal(err)
	}
	if c := connection(); !strings.HasPrefix(c, "tdb_") {
		t.Fatalf("after the job the tenant uses %q", c)
	}
	var state, stage string
	if err := pool.QueryRow("SELECT state, stage FROM job_executions WHERE type = 'tenancy.database_transfer'").Scan(&state, &stage); err != nil || state != "succeeded" || stage != "moved" {
		t.Fatalf("job = %s/%s, %v", state, stage, err)
	}
}
