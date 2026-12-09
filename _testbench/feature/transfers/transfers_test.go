package transfers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/tests/packages/tenancy/feature/fixture"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/http/featuretest"
	corejobs "github.com/gorazana/core/jobs"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/kernel/scope"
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
	app := fixture.Boot(t)
	fixture.InstallLocalisation(t, app)
	for _, command := range []string{"migrate", fixture.InstallModulesCommand(t, app), "db:seed"} {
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
		platform = fixture.SignIn(t, app, "localhost", "platform@example.test", password)
		operator = featuretest.ID(platform.JSON("GET", "/api/me", nil, 200)["data"])
	}
	// The one-second deadline exercises enqueueing a move, not schema setup.
	// Provision through the same real use case outside that HTTP deadline.
	if operator == 0 {
		t.Fatal("missing fixture operator")
	}
	admin, err := facades.Resolve[*usecases.Administration](providers.AdministrationBinding)
	if err != nil {
		t.Fatal(err)
	}
	// The operator creates the tenant as itself (ADR-23 R59.8.2) through
	// the one creation use case (R62.3).
	asOperator := scope.WithActor(scope.WithTenant(t.Context(), 0), scope.Actor{ID: scope.ActorID(operator), Kind: scope.User})
	created, _, err := admin.Create(asOperator, usecases.TenantInput{Name: "Northwind", Slug: "northwind", Host: "northwind.example.test", OperatorID: operator})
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
	registry, err := module.Of(app)
	if err != nil {
		t.Fatal(err)
	}
	definition, found := corejobs.Jobs.Get(registry, usecases.TransferJob)
	if !found || definition.Name != usecases.TransferJob || definition.Timeout != 6*time.Hour || definition.MaxAttempts != 3 || definition.Backoff != time.Minute || !definition.Unique {
		t.Fatal("tenancy.database_transfer lost its execution policy")
	}
	handle, typed := definition.Handle.(func(context.Context, usecases.TransferPayload) error)
	if !typed {
		t.Fatalf("unexpected transfer handler: %T", definition.Handle)
	}
	jobContext := scope.WithActor(t.Context(), scope.Actor{ID: scope.ActorID(operator), Kind: scope.User})
	// A job carries its dispatcher's actor and re-checks it through authz
	// (ADR-23 R41, R59.7.4 point 5; ADR-24 R65): the Gate answers for the
	// carried actor's grants, not for a request credential.
	if !app.MakeGate().WithContext(jobContext).Allows("tenancy.databases.transfer", nil) {
		t.Fatal("the carried actor's grant was not honoured at the Gate")
	}
	zero := scope.WithActor(t.Context(), scope.Actor{Kind: scope.User})
	if err := handle(zero, payload); errs.KindOf(err) != errs.Forbidden || connection() != "sqlite" {
		t.Fatalf("zero requester was not permanently denied before transfer: %v", err)
	}
	if synthetic {
		identity, _ := fixture.Synthetic(t)
		// Deactivating the fixture principal takes all of its grants'
		// effect away; the already-dispatched request must still be
		// rejected by the checker.
		if err := identity.Deactivate(scope.WithTenant(t.Context(), 0), scope.ActorID(operator)); err != nil {
			t.Fatal(err)
		}
		if app.MakeGate().WithContext(jobContext).Allows("tenancy.databases.transfer", nil) {
			t.Fatal("a deactivated carried actor was allowed at the Gate")
		}
		if err := handle(jobContext, payload); errs.KindOf(err) != errs.Forbidden || connection() != "sqlite" {
			t.Fatalf("revoked requester was not permanently denied before transfer: %v", err)
		}
		// Restore an active principal and its declared permissions for the
		// success case, using exactly the existing fixture grant path.
		fixture.LandlordRoute(t, app, "platform@example.test")
	}
	if err := handle(jobContext, payload); err != nil {
		t.Fatal(err)
	}
	moved := connection()
	if !strings.HasPrefix(moved, "tdb_") {
		t.Fatalf("after the job the tenant uses %q", moved)
	}
	// Completion is the existing owner journal, not a second Jobs progress row.
	var status, pending, cleanup string
	if err := pool.QueryRow("SELECT status, pending_connection, cleanup_connection FROM tenants WHERE id = ?", tenant).Scan(&status, &pending, &cleanup); err != nil {
		t.Fatal(err)
	}
	if status != "active" || pending != "" || cleanup != "" {
		t.Fatalf("incomplete transfer journal: status=%q pending=%q cleanup=%q connection=%q", status, pending, cleanup, moved)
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
