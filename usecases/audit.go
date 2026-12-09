package usecases

import (
	"context"
	"fmt"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/audit"
)

// AuditTypes are the events Tenancy records; the provider declares them.
var AuditTypes = []audit.Type{
	{Name: "tenancy.tenant.created", Version: 1},
	{Name: "tenancy.tenant.updated", Version: 1},
	{Name: "tenancy.tenant.status_changed", Version: 1},
	{Name: "tenancy.tenant.archived", Version: 1},
	{Name: "tenancy.tenant.restored", Version: 1},
	{Name: "tenancy.tenant.profile_saved", Version: 1},
	{Name: "tenancy.tenant.logo_changed", Version: 1},
	{Name: "tenancy.domain.added", Version: 1},
	{Name: "tenancy.domain.removed", Version: 1},
	{Name: "tenancy.domain.primary_changed", Version: 1},
	{Name: "tenancy.member.added", Version: 1},
	{Name: "tenancy.tier.saved", Version: 1},
	{Name: "tenancy.tier.deleted", Version: 1},
	{Name: "tenancy.database.migrated", Version: 1},
	{Name: "tenancy.database.transferred", Version: 1},
	{Name: "tenancy.resolution.failed", Version: 1},
	// Released history: an owner account created by an operator before
	// ADR-23 R43.
	{Name: "tenancy.owner.provisioned", Version: 1},
	// ADR-23 R62.5: an operator's owner invitation and link actions, with
	// the account, purpose and whether it was mailed; never a link.
	{Name: "tenancy.owner.invited", Version: 1},
	{Name: "tenancy.owner.link_issued", Version: 1},
	{Name: "tenancy.owner.link_revoked", Version: 1},
	{Name: "tenancy.owner.reset_link_issued", Version: 1},
}

// Recorder records Tenancy events; its zero value records nothing.
type Recorder struct {
	Writer corecontracts.AuditWriter
	// ReportFailure reports an append failure once, without retrying or auditing it.
	// It must not log raw errors or event payloads; adapters supply safe logging.
	ReportFailure func(context.Context)
}

// done records an action's outcome and returns its error unchanged.
func (r Recorder) done(ctx context.Context, action, kind string, id any, label string, err error, changes []corecontracts.AuditChange, metadata map[string]string) error {
	if r.Writer == nil {
		return err
	}
	outcome := corecontracts.AuditSuccess
	if err != nil {
		outcome = corecontracts.AuditFailed
		if metadata == nil {
			metadata = map[string]string{}
		}
		metadata["error"] = err.Error()
	}
	subject := ""
	if id != nil && fmt.Sprint(id) != "0" && fmt.Sprint(id) != "" {
		subject = fmt.Sprint(id)
	}
	recordErr := r.Writer.Record(ctx, corecontracts.AuditEvent{Type: "tenancy." + action, Module: "tenancy", Action: action, Outcome: outcome,
		SubjectKind: kind, SubjectID: subject, SubjectLabel: label, Changes: changes, Metadata: metadata})
	if recordErr != nil && r.ReportFailure != nil {
		r.ReportFailure(ctx)
	}
	return err
}

func after(fields map[string]any) []corecontracts.AuditChange {
	changes := []corecontracts.AuditChange{}
	for _, name := range []string{"name", "slug", "status", "tier", "license_status", "license_starts_at", "license_ends_at", "host", "code", "active", "connection_target"} {
		if v, ok := fields[name]; ok {
			changes = append(changes, corecontracts.AuditChange{Field: name, After: v})
		}
	}
	return changes
}
