package usecases

import (
	"context"
	"errors"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// domainRepository keeps one tenant's domains in memory for both ports.
type domainRepository struct {
	tenantRepository
	contracts.AdministrationRepository
	domains  []domain.Domain
	held     *administrationLocks
	switches int
	removals int
}

func (r *domainRepository) Domains(_ context.Context, ids ...uint) (map[uint][]domain.Domain, error) {
	return map[uint][]domain.Domain{ids[0]: append([]domain.Domain{}, r.domains...)}, nil
}
func (r *domainRepository) TenantDetails(_ context.Context, id uint) (contracts.TenantDetails, error) {
	return contracts.TenantDetails{Tenant: r.tenant, Domains: append([]domain.Domain{}, r.domains...)}, nil
}
func (r *domainRepository) SetPrimaryDomain(_ context.Context, _ uint, host string) error {
	if r.held.held == 0 || !r.held.exclusive {
		return errors.New("primary switched without the exclusive tenant lock")
	}
	r.switches++
	for i := range r.domains {
		r.domains[i].Primary = r.domains[i].Host == host
	}
	return nil
}
func (r *domainRepository) RemoveDomain(_ context.Context, _ uint, host string) error {
	// ADR-23 R61.1: a host leaves a tenant only under its exclusive lock.
	if r.held.held == 0 || !r.held.exclusive {
		return errors.New("domain removed without the exclusive tenant lock")
	}
	r.removals++
	return nil
}

type auditLog struct{ events []corecontracts.AuditEvent }

func (l *auditLog) Record(_ context.Context, event corecontracts.AuditEvent) error {
	l.events = append(l.events, event)
	return nil
}

func primaryFixture(tenant domain.Tenant) (*domainRepository, *Manage, *Administration, *auditLog) {
	locks := &administrationLocks{}
	repo := &domainRepository{tenantRepository: tenantRepository{tenant: tenant}, held: locks,
		domains: []domain.Domain{{Host: "a.example.test", Primary: true}, {Host: "b.example.test"}}}
	manage := NewManage(repo, nil, locks)
	log := &auditLog{}
	manage.Writer = log
	admin := NewAdministration(repo, manage, locks)
	admin.Writer = log
	return repo, manage, admin, log
}

func TestMakePrimaryDomainSwitchesUnderTheLockAndIsAudited(t *testing.T) {
	repo, manage, _, log := primaryFixture(domain.Tenant{ID: 7, Status: domain.StatusActive})
	if err := manage.MakePrimaryDomain(context.Background(), 7, "B.example.test"); err != nil {
		t.Fatal(err)
	}
	if repo.switches != 1 || repo.domains[0].Primary || !repo.domains[1].Primary {
		t.Fatalf("switch %+v", repo.domains)
	}
	event := log.events[len(log.events)-1]
	if event.Type != "tenancy.domain.primary_changed" || event.Outcome != corecontracts.AuditSuccess || len(event.Changes) != 1 ||
		event.Changes[0].Before != "a.example.test" || event.Changes[0].After != "b.example.test" {
		t.Fatalf("audit %+v", event)
	}
	if err := manage.MakePrimaryDomain(context.Background(), 7, "elsewhere.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign host: %v", err)
	}
	if err := manage.MakePrimaryDomain(context.Background(), 7, "bad host"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid host: %v", err)
	}
	// An unparsable host is refused before any lookup, like AddDomain.
	if repo.switches != 1 || len(log.events) != 2 || log.events[1].Outcome != corecontracts.AuditFailed {
		t.Fatalf("refused switches wrote or were not audited: %d %+v", repo.switches, log.events)
	}
}

func TestMakePrimaryDomainIsFencedLikeOtherDomainChanges(t *testing.T) {
	for _, tenant := range []domain.Tenant{{ID: 7, Status: domain.StatusMoving}, {ID: 7, Status: domain.StatusArchived}} {
		repo, manage, _, _ := primaryFixture(tenant)
		if err := manage.MakePrimaryDomain(context.Background(), 7, "b.example.test"); err == nil || repo.switches != 0 {
			t.Fatalf("%s tenant switched primary: %v", tenant.Status, err)
		}
	}
}

func TestRemovingThePrimaryDomainIsRefusedUntilAnotherIsPrimary(t *testing.T) {
	repo, manage, admin, _ := primaryFixture(domain.Tenant{ID: 7, Status: domain.StatusActive})
	if err := admin.RemoveDomain(context.Background(), 7, "a.example.test"); !errors.Is(err, domain.ErrPrimaryDomain) || repo.removals != 0 {
		t.Fatalf("primary removal: %v (%d)", err, repo.removals)
	}
	if err := manage.MakePrimaryDomain(context.Background(), 7, "b.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := admin.RemoveDomain(context.Background(), 7, "a.example.test"); err != nil || repo.removals != 1 {
		t.Fatalf("former primary removal: %v", err)
	}
	repo.domains = repo.domains[1:]
	if err := admin.RemoveDomain(context.Background(), 7, "b.example.test"); err != nil || repo.removals != 2 {
		t.Fatalf("last domain removal: %v", err)
	}
}
