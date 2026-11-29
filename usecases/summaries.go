package usecases

import (
	"context"
	"errors"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Summaries reads several tenants for landlord lists, keyed by ID: the tenant
// (with its tier state) and, when domains is set, its domains ordered by
// host. It leaves out operators, the tier record and restore claims, which
// Get adds for the tenant page. Unknown IDs are absent from the map. With a
// TenantBatch repository it runs a fixed number of statements however many
// IDs it is given (PERF-F7); otherwise it reads them one at a time.
func (a *Administration) Summaries(ctx context.Context, ids []uint, domains bool) (map[uint]TenantDetails, error) {
	out := map[uint]TenantDetails{}
	unique, seen := []uint{}, map[uint]bool{}
	for _, id := range ids {
		if id != 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return out, nil
	}
	batch, ok := a.repo.(contracts.TenantBatch)
	if !ok {
		for _, id := range unique {
			details, err := a.repo.TenantDetails(ctx, id)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !domains {
				details.Domains = []domain.Domain{}
			}
			details.Operators, details.Tier = []domain.Operator{}, nil
			out[id] = details
		}
		return out, nil
	}
	tenants, err := batch.TenantsByID(ctx, unique...)
	if err != nil {
		return nil, err
	}
	hosts := map[uint][]domain.Domain{}
	if domains && len(tenants) > 0 {
		found := make([]uint, 0, len(tenants))
		for _, t := range tenants {
			found = append(found, t.ID)
		}
		if hosts, err = batch.Domains(ctx, found...); err != nil {
			return nil, err
		}
	}
	for _, t := range tenants {
		details := TenantDetails{Tenant: t, Domains: []domain.Domain{}, Operators: []domain.Operator{}}
		details.Domains = append(details.Domains, hosts[t.ID]...)
		out[t.ID] = details
	}
	return out, nil
}
