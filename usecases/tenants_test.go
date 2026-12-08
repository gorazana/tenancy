package usecases

import (
	"context"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	securityfake "github.com/gorazana/core/contracts/security/fake"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// ADR-23 R60.1: a single deployment answers Unavailable until its one
// organisation is provisioned, then that id, stable for the process.
func TestSingleBeforeAndAfterProvisioning(t *testing.T) {
	selection := uint(0)
	reads := 0
	tenants := NewTenants(nil, nil, nil, func() string { return ModeSingle }, func() uint { reads++; return selection })
	id, single, err := tenants.Single(t.Context())
	if id != 0 || !single || errs.KindOf(err) != errs.Unavailable || !errs.Is(err, "tenancy.single.unavailable") {
		t.Fatalf("Single before provisioning = (%d, %v, %v); want (0, true, tenancy.single.unavailable)", id, single, err)
	}
	selection = 7
	for range 3 {
		if id, single, err := tenants.Single(t.Context()); id != 7 || !single || err != nil {
			t.Fatalf("Single after provisioning = (%d, %v, %v)", id, single, err)
		}
	}
	selection = 9
	if id, _, _ := tenants.Single(t.Context()); id != 7 || reads != 2 {
		t.Fatalf("Single changed to %d after %d reads; want 7 kept after 2", id, reads)
	}
	multi := NewTenants(nil, nil, nil, func() string { return ModeMulti }, func() uint { return 7 })
	if id, single, err := multi.Single(t.Context()); id != 0 || single || err != nil {
		t.Fatalf("multi Single = (%d, %v, %v)", id, single, err)
	}
	invalid := NewTenants(nil, nil, nil, func() string { return "invalid" }, func() uint { return 7 })
	if id, single, err := invalid.Single(t.Context()); id != 0 || !single || errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("invalid Single = (%d, %v, %v); never read as multi", id, single, err)
	}
}

// singleHosts answers every tenant host with tenant 8.
type singleHosts struct{ contracts.Repository }

func (singleHosts) FindByHost(context.Context, string) (*domain.Tenant, error) {
	return &domain.Tenant{ID: 8, Status: domain.StatusActive}, nil
}

func (singleHosts) Get(context.Context, uint) (*domain.Tenant, error) {
	return &domain.Tenant{ID: 8, Status: domain.StatusActive}, nil
}

// A single deployment serves only its one organisation's hosts; an unread
// selection or an invalid mode answers Unavailable, never another tenant.
func TestEnterHostInASingleDeployment(t *testing.T) {
	request := &securityfake.Request{HostName: "tenant.example.test"}
	for _, tc := range []struct {
		mode      string
		selection uint
		fails     bool
		kind      errs.Kind
		want      kernelscope.TenantID
	}{
		{ModeSingle, 8, false, 0, 8},
		{ModeSingle, 7, true, errs.NotFound, 0},
		{ModeSingle, 0, true, errs.Unavailable, 0},
		{"invalid", 8, true, errs.Unavailable, 0},
		{ModeMulti, 0, false, 0, 8},
	} {
		tenants := NewTenants(NewResolve(singleHosts{}, &countingLocks{}), singleHosts{}, []string{"admin.example.test"}, func() string { return tc.mode }, func() uint { return tc.selection })
		scoped, release, err := tenants.EnterHost(t.Context(), request)
		got := kernelscope.TenantID(0)
		if err == nil {
			got = kernelscope.From(scoped).Tenant
			release()
		}
		if got != tc.want || (err != nil) != tc.fails || (tc.fails && errs.KindOf(err) != tc.kind) {
			t.Fatalf("%s/%d: EnterHost = %d, %v; want %d, kind %v", tc.mode, tc.selection, got, err, tc.want, tc.kind)
		}
		if tc.mode == ModeSingle && tc.selection == 8 {
			scoped, release, err := tenants.EnterHost(t.Context(), &securityfake.Request{HostName: "ADMIN.example.test"})
			if err != nil || kernelscope.From(scoped).Tenant != 0 {
				t.Fatalf("installation host = %v", err)
			}
			release()
		}
	}
}

// Inside an operation that selected the tenant's store, Locate answers that
// store; another tenant's selection is ignored.
func TestLocateHonoursTheEnteredStoreOfItsTenantOnly(t *testing.T) {
	repo, _, _ := fixture()
	stores := NewStores(repo, namedStores{})
	entered := contracts.WithStore(kernelscope.WithTenant(t.Context(), 7), "isolated")
	if store, err := stores.Locate(entered, 7); err != nil || store.Connection != "isolated" {
		t.Fatalf("Locate inside Enter = %+v, %v", store, err)
	}
	other := contracts.WithStore(kernelscope.WithTenant(t.Context(), 9), "isolated")
	if store, err := stores.Locate(other, 7); err != nil || store.Connection != "shared" {
		t.Fatalf("Locate with another tenant's selection = %+v, %v", store, err)
	}
	repo.tenant.Status = domain.StatusMoving
	if _, err := stores.Locate(t.Context(), 7); errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("Locate(moving) = %v; want Unavailable", err)
	}
	if store, err := stores.Locate(entered, 7); err != nil || store.Connection != "isolated" {
		t.Fatalf("the operation holding the tenant lost its store: %+v, %v", store, err)
	}
}

// namedStores answers every connection as registered, without a prefix.
type namedStores struct{}

func (namedStores) StoreOf(_ context.Context, connection string) (coretenancy.Store, error) {
	return coretenancy.Store{Connection: connection}, nil
}

type refusalWriter struct{ events []corecontracts.AuditEvent }

func (w *refusalWriter) Record(_ context.Context, event corecontracts.AuditEvent) error {
	w.events = append(w.events, event)
	return nil
}

// MAINT-010, PERF-F2: Enter records only refusals (a suspended tenant or one
// outside its licence); busy tenants and outages are not audited.
func TestEnterRecordsOnlyRefusals(t *testing.T) {
	suspended := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusSuspended}
	moving := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusMoving}
	for name, tc := range map[string]struct {
		repo   *failingTenants
		events int
	}{
		"suspended": {&failingTenants{tenant: suspended}, 1},
		"moving":    {&failingTenants{tenant: moving}, 0},
		"outage":    {&failingTenants{err: errOutage}, 0},
	} {
		writer := &refusalWriter{}
		tenants := NewTenants(NewResolve(tc.repo, failingLocks{}), tc.repo, nil, func() string { return ModeMulti }, func() uint { return 0 })
		tenants.Recorder = Recorder{Writer: writer}
		if _, _, err := tenants.Enter(t.Context(), 7); err == nil {
			t.Fatalf("%s: Enter succeeded", name)
		}
		if len(writer.events) != tc.events {
			t.Fatalf("%s: %d audit events, want %d", name, len(writer.events), tc.events)
		}
		if tc.events == 1 {
			event := writer.events[0]
			if event.Type != "tenancy.resolution.failed" || event.Outcome != corecontracts.AuditDenied || event.SubjectID != "7" || event.Metadata["reason"] != "tenant_unavailable" {
				t.Fatalf("%s: event %+v", name, event)
			}
		}
	}
}
