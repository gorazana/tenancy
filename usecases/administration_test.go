package usecases

import (
	"context"
	"errors"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"testing"
)

type administrationRepository struct {
	contracts.AdministrationRepository
	writes int
}

func (r *administrationRepository) UpdateTenant(context.Context, uint, contracts.TenantInput) error {
	r.writes++
	return nil
}
func (r *administrationRepository) ArchiveTenant(context.Context, uint, bool) error {
	r.writes++
	return nil
}

type administrationLocks struct {
	held      int
	exclusive bool
}

func (l *administrationLocks) Acquire(ctx context.Context, _ string, exclusive bool) (context.Context, func(), error) {
	l.held++
	l.exclusive = exclusive
	return ctx, func() { l.held-- }, nil
}
func TestAdministrationFencesMetadataChangesDuringTransfers(t *testing.T) {
	for _, tenant := range []domain.Tenant{{ID: 7, Status: domain.StatusMoving}, {ID: 7, Status: domain.StatusActive, PendingConnection: "target"}, {ID: 7, Status: domain.StatusActive, CleanupConnection: "source"}} {
		repo := &administrationRepository{}
		locks := &administrationLocks{}
		manage := NewManage(&tenantRepository{tenant: tenant}, nil, locks)
		admin := NewAdministration(repo, manage, locks)
		if err := admin.Update(context.Background(), 7, TenantInput{Name: "Renamed", Slug: "renamed"}); !errors.Is(err, domain.ErrBusy) {
			t.Fatalf("rename moving tenant: %v", err)
		}
		if err := admin.Archive(context.Background(), 7); !errors.Is(err, domain.ErrBusy) {
			t.Fatalf("archive moving tenant: %v", err)
		}
		if repo.writes != 0 || locks.held != 0 || !locks.exclusive {
			t.Fatalf("writes=%d locks=%+v", repo.writes, locks)
		}
	}
}

type tierAdministrationRepository struct {
	contracts.AdministrationRepository
	tiers  []domain.Tier
	writes int
}

func (r *tierAdministrationRepository) Tiers(context.Context) ([]domain.Tier, error) {
	return r.tiers, nil
}
func (r *tierAdministrationRepository) SaveTier(context.Context, contracts.TierInput) error {
	r.writes++
	return nil
}
func TestTierCreateAndUpdateAreDistinctWhileCatalogueLocked(t *testing.T) {
	repo := &tierAdministrationRepository{tiers: []domain.Tier{{Code: "existing"}}}
	locks := &administrationLocks{}
	admin := NewAdministration(repo, nil, locks)
	if err := admin.CreateTier(context.Background(), TierInput{Code: "existing", Name: "Changed", Active: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("create overwrote existing: %v", err)
	}
	if err := admin.UpdateTier(context.Background(), TierInput{Code: "missing", Name: "Changed", Active: true}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("update created missing: %v", err)
	}
	if repo.writes != 0 || locks.held != 0 {
		t.Fatalf("writes=%d locks=%d", repo.writes, locks.held)
	}
	if err := admin.CreateTier(context.Background(), TierInput{Code: "new", Name: "New", Active: true}); err != nil {
		t.Fatal(err)
	}
	if err := admin.UpdateTier(context.Background(), TierInput{Code: "existing", Name: "Existing", Active: true}); err != nil {
		t.Fatal(err)
	}
	if repo.writes != 2 || locks.held != 0 {
		t.Fatalf("writes=%d locks=%d", repo.writes, locks.held)
	}
}

func TestArchivedTenantAllowsOnlyRestoreMetadataMutation(t *testing.T) {
	repo := &administrationRepository{}
	locks := &administrationLocks{}
	manage := NewManage(&tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusArchived}}, nil, locks)
	admin := NewAdministration(repo, manage, locks)
	if err := admin.Update(context.Background(), 7, TenantInput{Name: "Changed", Slug: "changed"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("archived rename: %v", err)
	}
	if err := manage.SetStatus(context.Background(), 7, domain.StatusActive); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("archived activate: %v", err)
	}
	if err := manage.AddDomain(context.Background(), 7, "new.example.test"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("archived domain: %v", err)
	}
	if err := admin.Restore(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if repo.writes != 1 || locks.held != 0 {
		t.Fatalf("writes=%d locks=%d", repo.writes, locks.held)
	}
}

func (r *tierAdministrationRepository) UpdateTenant(context.Context, uint, contracts.TenantInput) error {
	r.writes++
	return nil
}
func TestMetadataCanBeEditedWhileAssignedTierIsInactive(t *testing.T) {
	repo := &tierAdministrationRepository{tiers: []domain.Tier{{Code: "suspended", Active: false}}}
	locks := &administrationLocks{}
	manage := NewManage(&tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, TierCode: "suspended"}}, nil, locks)
	admin := NewAdministration(repo, manage, locks)
	if err := admin.Update(context.Background(), 7, TenantInput{Name: "Renamed during tier suspension", Slug: "renamed", TierCode: "suspended"}); err != nil {
		t.Fatal(err)
	}
	if err := admin.Update(context.Background(), 7, TenantInput{Name: "Renamed", Slug: "renamed", TierCode: "missing"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("unknown tier assignment: %v", err)
	}
	if repo.writes != 1 || locks.held != 0 {
		t.Fatalf("writes=%d locks=%d", repo.writes, locks.held)
	}
}
