package transfers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"app/bootstrap"
	"app/tests/packages/tenancy/feature/fixture"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	"github.com/gorazana/core/module"
	"github.com/gorazana/tenancy/http/controllers"
	"github.com/gorazana/tenancy/providers"
	"github.com/gorazana/tenancy/usecases"
)

const password = "Synthetic-transfer-fixture-618!"

// PERF-003: the tenant page dispatches a move without executing it in the
// request. The registered Tenancy handler performs the move afterward.
// The capture dispatcher models the Jobs port; it does not test Jobs durability.
func TestMoveStartedFromThePageDispatchesRegisteredJob(t *testing.T) {
	t.Setenv("FAKEAUTH_TEST_ONLY", "1")
	config := facades.Config()
	directory := t.TempDir()
	for key, value := range map[string]any{
		"labels.product": "", "app.env": "testing", "database.default": "sqlite", "database.connections.sqlite.database": filepath.Join(directory, "landlord.sqlite"),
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
	fixture.InstallLocalisation(t, app)
	for _, command := range []string{"migrate", "db:seed"} {
		if err := app.MakeArtisan().Call(command); err != nil {
			t.Fatal(command, err)
		}
	}
	controller, err := facades.Resolve[*controllers.LandlordController](providers.LandlordControllerBinding)
	if err != nil {
		t.Fatal(err)
	}
	jobs := &captureDispatcher{}
	controller.SetJobs(jobs)
	t.Cleanup(func() { controller.SetJobs(nil) })
	router, synthetic := fixture.LandlordRoute(t, app, "platform@example.test")
	platform := featuretest.New(t, router, "localhost")
	var operator uint
	if synthetic {
		platform.JSON("GET", "/api/admin/tenants", nil, 200)
		operator = 41
	} else {
		platform.Login("platform@example.test", password)
		operator = featuretest.ID(platform.JSON("GET", "/api/me", nil, 200)["data"])
	}
	// The one-second deadline exercises enqueueing a move, not schema setup.
	// Provision through the same real use case outside that HTTP deadline.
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
	// An unknown destination is refused before reaching the dispatcher.
	platform.Send("POST", path, form(url.Values{"destination": {"elsewhere"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	if len(jobs.requests) != 0 {
		t.Fatalf("invalid destination dispatched %d jobs", len(jobs.requests))
	}
	if c := connection(); c != "sqlite" {
		t.Fatalf("invalid destination changed the tenant connection to %q", c)
	}
	platform.Send("POST", path, form(url.Values{"destination": {"new"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	platform.Send("POST", path, form(url.Values{"destination": {"new"}, "confirm": {"1"}}), "application/x-www-form-urlencoded", "", 303)
	if len(jobs.requests) != 2 {
		t.Fatalf("repeated valid requests dispatched %d jobs, want 2", len(jobs.requests))
	}
	first, repeated := jobs.requests[0], jobs.requests[1]
	for _, dispatched := range jobs.requests {
		if dispatched.request.Type != usecases.TransferJob || dispatched.request.RequestedBy != operator || dispatched.request.System {
			t.Fatalf("incorrect transfer request: %+v", dispatched.request)
		}
	}
	if first.request.IdempotencyKey == "" || first.request.IdempotencyKey != repeated.request.IdempotencyKey {
		t.Fatalf("repeated move keys = %q and %q", first.request.IdempotencyKey, repeated.request.IdempotencyKey)
	}
	if !bytes.Equal(first.payload, repeated.payload) {
		t.Fatalf("repeated move payloads differ: %s / %s", first.payload, repeated.payload)
	}
	var payload usecases.TransferPayload
	if err := json.Unmarshal(first.payload, &payload); err != nil {
		t.Fatal(err)
	}
	wantPayload := usecases.TransferPayload{Tenant: tenant, Destination: "new", From: "sqlite"}
	if payload != wantPayload {
		t.Fatalf("transfer payload = %+v, want %+v", payload, wantPayload)
	}
	// The fixture deduplicates by type and key, matching the dispatcher port's
	// contract. Stable keys and payloads above are Tenancy's responsibility.
	if len(jobs.executions) != 1 || first.id != repeated.id {
		t.Fatalf("capture dispatcher retained %d executions: %q / %q", len(jobs.executions), first.id, repeated.id)
	}
	if c := connection(); c != "sqlite" {
		t.Fatalf("the request moved the tenant itself: %s", c)
	}
	page := platform.Page(fmt.Sprintf("/admin/tenants/%d?tab=database", tenant))
	shell, _ := page.Props["shell"].(map[string]any)
	if status, _ := shell["status"].(string); !strings.HasPrefix(status, "The move has started") {
		t.Fatalf("notice = %q", status)
	}

	// Invoke the actual registered handler with a fresh execution context,
	// after both HTTP requests have finished.
	types, err := module.Current().JobTypeList()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(types, func(job corecontracts.JobDefinition) bool { return job.Type == usecases.TransferJob })
	if index < 0 || types[index].Tenant || types[index].Ability != "tenancy.databases.transfer" || types[index].Handle == nil {
		t.Fatal("tenancy.database_transfer is not a permission-checked platform job")
	}
	run := &transferRun{dispatch: first}
	if err := types[index].Handle(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	moved := connection()
	if !strings.HasPrefix(moved, "tdb_") {
		t.Fatalf("after the job the tenant uses %q", moved)
	}
	if run.stage != "moved" || run.facts["tenant"] != fmt.Sprint(tenant) || run.facts["connection"] != moved {
		t.Fatalf("transfer progress = %q %v; connection = %q", run.stage, run.facts, moved)
	}
}

type capturedDispatch struct {
	request corecontracts.JobRequest
	payload []byte
	id      string
}

type captureDispatcher struct {
	requests   []capturedDispatch
	executions map[string]capturedDispatch
}

func (d *captureDispatcher) Dispatch(_ context.Context, request corecontracts.JobRequest) (string, error) {
	payload, err := json.Marshal(request.Payload)
	if err != nil {
		return "", err
	}
	if d.executions == nil {
		d.executions = make(map[string]capturedDispatch)
	}
	key := request.Type + "\\x00" + request.IdempotencyKey
	execution, exists := d.executions[key]
	if !exists {
		execution = capturedDispatch{request: request, payload: payload, id: fmt.Sprintf("transfer-fixture-%d", len(d.executions)+1)}
		d.executions[key] = execution
	}
	d.requests = append(d.requests, capturedDispatch{request: request, payload: payload, id: execution.id})
	return execution.id, nil
}

type transferRun struct {
	dispatch capturedDispatch
	stage    string
	facts    map[string]string
}

func (r *transferRun) ID() string                   { return r.dispatch.id }
func (*transferRun) Attempt() int                   { return 1 }
func (r *transferRun) RequestedBy() uint            { return r.dispatch.request.RequestedBy }
func (r *transferRun) Payload(into any) error       { return json.Unmarshal(r.dispatch.payload, into) }
func (*transferRun) Cancelled(context.Context) bool { return false }
func (r *transferRun) Stage(_ context.Context, name string, facts map[string]string) error {
	r.stage, r.facts = name, facts
	return nil
}
