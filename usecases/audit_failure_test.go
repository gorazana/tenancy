package usecases

import (
	"context"
	"errors"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type appendFailureWriter struct {
	calls int
	err   error
	event corecontracts.AuditEvent
}

func (w *appendFailureWriter) Record(_ context.Context, event corecontracts.AuditEvent) error {
	w.calls++
	w.event = event
	return w.err
}

func TestRecorderReportsAppendFailureOnceAndPreservesBusinessResult(t *testing.T) {
	businessFailure := errors.New("synthetic business failure")
	for _, businessErr := range []error{nil, businessFailure} {
		for _, appendErr := range []error{nil, errors.New("synthetic secret must not be logged")} {
			writer := &appendFailureWriter{err: appendErr}
			reports := 0
			ctx := context.Background()
			recorder := Recorder{Writer: writer, ReportFailure: func(got context.Context) {
				reports++
				if got != ctx {
					t.Fatal("reporter lost request correlation context")
				}
			}}
			got := recorder.done(ctx, "tenant.created", "tenant", 7, "Synthetic tenant", businessErr,
				[]corecontracts.AuditChange{{Field: "name", After: "synthetic-private-name"}},
				map[string]string{"synthetic": "private-value"})
			if got != businessErr {
				t.Fatalf("business result changed: got %v, want %v", got, businessErr)
			}
			wantReports := 0
			if appendErr != nil {
				wantReports = 1
			}
			if writer.calls != 1 || reports != wantReports {
				t.Fatalf("append calls=%d reports=%d, want 1/%d", writer.calls, reports, wantReports)
			}
			wantOutcome := corecontracts.AuditSuccess
			if businessErr != nil {
				wantOutcome = corecontracts.AuditFailed
			}
			if writer.event.Type != "tenancy.tenant.created" || writer.event.Outcome != wantOutcome {
				t.Fatalf("wrong event: %+v", writer.event)
			}
		}
	}
}

func TestRecorderOptionalWriterAndReporter(t *testing.T) {
	businessErr := errors.New("synthetic failure")
	reports := 0
	recorder := Recorder{ReportFailure: func(context.Context) { reports++ }}
	if got := recorder.done(context.Background(), "tenant.created", "tenant", nil, "", businessErr, nil, nil); got != businessErr || reports != 0 {
		t.Fatalf("missing optional writer changed result or reported: %v / %d", got, reports)
	}
	writer := &appendFailureWriter{err: errors.New("synthetic append failure")}
	recorder = Recorder{Writer: writer}
	if got := recorder.done(context.Background(), "tenant.created", "tenant", nil, "", nil, nil, nil); got != nil || writer.calls != 1 {
		t.Fatalf("missing reporter changed result or retried: %v / %d", got, writer.calls)
	}
}

type auditCreateRepository struct {
	contracts.Repository
	created *domain.Tenant
	err     error
}

func (r *auditCreateRepository) Create(context.Context, string, string, string, uint) (*domain.Tenant, error) {
	return r.created, r.err
}

type auditCreateStorage struct{ contracts.Storage }

func (auditCreateStorage) SharedConnection() string              { return "synthetic_shared" }
func (auditCreateStorage) Prepare(context.Context, string) error { return nil }

func TestManageCreateKeepsCreatedTenantWhenAuditAppendFails(t *testing.T) {
	created := &domain.Tenant{ID: 7, Name: "Synthetic tenant"}
	repo := &auditCreateRepository{created: created}
	manage := NewManage(repo, auditCreateStorage{}, nil)
	writer := &appendFailureWriter{err: errors.New("synthetic append failure")}
	reports := 0
	manage.Recorder = Recorder{Writer: writer, ReportFailure: func(context.Context) { reports++ }}
	got, err := manage.Create(kernelscope.WithActor(context.Background(), kernelscope.Actor{Kind: kernelscope.User, ID: 1}), "Synthetic tenant", "synthetic-tenant", 1)
	if err != nil || got != created || writer.calls != 1 || reports != 1 {
		t.Fatalf("creation result=%v, error=%v, append calls=%d, reports=%d", got, err, writer.calls, reports)
	}
}
