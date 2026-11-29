package workspace

import (
	"context"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

// Directory implements core TenantDirectory (names, status and exact
// domains) for landlord features such as support sessions. Callers have
// authorized the landlord operation.
type Directory struct{ admin *usecases.Administration }

var _ corecontracts.TenantDirectory = (*Directory)(nil)

func NewDirectory(admin *usecases.Administration) *Directory { return &Directory{admin: admin} }

func (d *Directory) Tenant(ctx context.Context, id uint) (corecontracts.TenantSummary, error) {
	found, err := d.Tenants(ctx, []uint{id})
	if err != nil {
		return corecontracts.TenantSummary{}, err
	}
	summary, ok := found[id]
	if !ok {
		return corecontracts.TenantSummary{}, domain.ErrNotFound
	}
	return summary, nil
}

// Tenants names several tenants at once (with their domains, ordered by
// host), in a fixed number of statements, for landlord lists (PERF-F7).
// Unknown IDs are absent; archived tenants are included, as Tenant does.
func (d *Directory) Tenants(ctx context.Context, ids []uint) (map[uint]corecontracts.TenantSummary, error) {
	found, err := d.admin.Summaries(ctx, ids, true)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]corecontracts.TenantSummary, len(found))
	for id, details := range found {
		s := summary(details.Tenant)
		for _, host := range details.Domains {
			s.Domains = append(s.Domains, host.Host)
		}
		out[id] = s
	}
	return out, nil
}

func (d *Directory) Search(ctx context.Context, query string, limit int) ([]corecontracts.TenantSummary, error) {
	if limit < 1 || limit > 100 {
		limit = 100
	}
	page, err := d.admin.List(ctx, usecases.TenantQuery{Search: query, Page: 1, PerPage: limit})
	if err != nil {
		return nil, err
	}
	out := make([]corecontracts.TenantSummary, 0, len(page.Tenants))
	for _, tenant := range page.Tenants {
		if tenant.Status != domain.StatusArchived {
			out = append(out, summary(tenant))
		}
	}
	return out, nil
}

func summary(t domain.Tenant) corecontracts.TenantSummary {
	return corecontracts.TenantSummary{ID: t.ID, Name: t.Name, Status: t.Status}
}
