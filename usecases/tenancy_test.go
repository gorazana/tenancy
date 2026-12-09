package usecases

import (
	"context"
	"errors"
	"testing"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type tenantRepository struct {
	contracts.Repository
	tenant   domain.Tenant
	member   bool
	claims   map[string]uint
	cutovers int
}

func (r *tenantRepository) Get(context.Context, uint) (*domain.Tenant, error) {
	v := r.tenant
	return &v, nil
}
func (r *tenantRepository) IsMember(context.Context, uint, uint) (bool, error) { return r.member, nil }
func (r *tenantRepository) ReserveConnection(_ context.Context, id uint, target string) error {
	if owner := r.claims[target]; owner != 0 && owner != id {
		return domain.ErrConnectionInUse
	}
	r.claims[target] = id
	return nil
}
func (r *tenantRepository) ReleaseConnection(_ context.Context, _ uint, target string) error {
	delete(r.claims, target)
	return nil
}
func (r *tenantRepository) StartMove(ctx context.Context, id uint, version uint64, target, identity string) error {
	if r.tenant.Version != version || r.tenant.Status != domain.StatusActive {
		return domain.ErrConflict
	}
	if identity != "" {
		if err := r.ReserveConnection(ctx, id, identity); err != nil {
			return err
		}
	}
	r.tenant.Status = domain.StatusMoving
	r.tenant.PendingConnection = target
	return nil
}
func (r *tenantRepository) Cutover(_ context.Context, _ uint, version uint64, target string) error {
	if r.tenant.Version != version || r.tenant.PendingConnection != target {
		return domain.ErrConflict
	}
	r.tenant.CleanupConnection = r.tenant.Connection
	r.tenant.Connection = target
	r.tenant.PendingConnection = ""
	r.tenant.Status = domain.StatusActive
	r.tenant.Version++
	r.cutovers++
	return nil
}
func (r *tenantRepository) ClearCleanup(_ context.Context, _ uint, source, identity string) error {
	if r.tenant.CleanupConnection != source {
		return domain.ErrConflict
	}
	r.tenant.CleanupConnection = ""
	delete(r.claims, identity)
	return nil
}

type tenantStorage struct {
	contracts.Storage
	copyError, cleanupError error
	empty                   bool
	copies, cleanups        int
	resumes                 []bool
	identities              map[string]string
}

func (*tenantStorage) SharedConnection() string { return "shared" }
func (s *tenantStorage) Identity(_ context.Context, connection string) (string, error) {
	if identity := s.identities[connection]; identity != "" {
		return identity, nil
	}
	return "identity-" + connection, nil
}
func (*tenantStorage) Prepare(context.Context, string) error                  { return nil }
func (*tenantStorage) ValidateTransfer(context.Context, string, string) error { return nil }
func (s *tenantStorage) Empty(context.Context, string, uint) (bool, error)    { return s.empty, nil }
func (s *tenantStorage) Copy(_ context.Context, _ uint, _, _ string, resume bool) error {
	s.copies++
	s.resumes = append(s.resumes, resume)
	return s.copyError
}
func (s *tenantStorage) Cleanup(context.Context, string, uint) error {
	s.cleanups++
	return s.cleanupError
}

type tenantLocks struct {
	held      int
	exclusive []bool
}

func (l *tenantLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	if key != "tenant:7" {
		panic("wrong lock key")
	}
	l.held++
	l.exclusive = append(l.exclusive, exclusive)
	return ctx, func() { l.held-- }, nil
}
func fixture() (*tenantRepository, *tenantStorage, *tenantLocks) {
	return &tenantRepository{tenant: domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusActive, Version: 1}, member: true, claims: map[string]uint{}}, &tenantStorage{empty: true}, &tenantLocks{}
}
func TestTransferFailurePreservesSourceAndResumes(t *testing.T) {
	repo, storage, locks := fixture()
	storage.copyError = errors.New("copy interrupted")
	operation := NewTransfer(repo, storage, locks)
	if err := operation.Execute(context.Background(), 7, "tenant-db"); !errors.Is(err, storage.copyError) {
		t.Fatal(err)
	}
	if repo.tenant.Connection != "shared" || repo.tenant.Status != domain.StatusMoving || repo.tenant.PendingConnection != "tenant-db" || storage.cleanups != 0 || locks.held != 0 {
		t.Fatalf("unsafe failed transfer: %+v", repo.tenant)
	}
	if err := operation.Execute(context.Background(), 7, "another-db"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	storage.copyError = nil
	if err := operation.Execute(context.Background(), 7, "tenant-db"); err != nil {
		t.Fatal(err)
	}
	if repo.tenant.Connection != "tenant-db" || repo.tenant.Status != domain.StatusActive || repo.tenant.CleanupConnection != "" || repo.cutovers != 1 || len(storage.resumes) != 2 || storage.resumes[0] || !storage.resumes[1] {
		t.Fatalf("unexpected completed transfer: %+v", repo.tenant)
	}
	for _, exclusive := range locks.exclusive {
		if !exclusive {
			t.Fatal("transfer did not fence request traffic")
		}
	}
}
func TestCleanupRetryDoesNotRecopyOrCutoverAgain(t *testing.T) {
	repo, storage, locks := fixture()
	repo.tenant.Connection = "old-isolated"
	repo.claims["identity-old-isolated"] = 7
	storage.cleanupError = errors.New("cleanup interrupted")
	operation := NewTransfer(repo, storage, locks)
	if err := operation.Execute(context.Background(), 7, "shared"); !errors.Is(err, storage.cleanupError) {
		t.Fatal(err)
	}
	if repo.tenant.Connection != "shared" || repo.tenant.Status != domain.StatusActive || repo.tenant.CleanupConnection != "old-isolated" || repo.claims["identity-old-isolated"] != 7 {
		t.Fatalf("lost cleanup retry state: %+v", repo.tenant)
	}
	if err := operation.Execute(context.Background(), 7, "other"); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	storage.cleanupError = nil
	if err := operation.Execute(context.Background(), 7, "shared"); err != nil {
		t.Fatal(err)
	}
	if storage.copies != 1 || repo.cutovers != 1 || repo.tenant.CleanupConnection != "" || repo.claims["identity-old-isolated"] != 0 {
		t.Fatalf("retry repeated transfer: %+v", repo.tenant)
	}
}
func TestTransferRejectsOccupiedDestinationBeforeMoving(t *testing.T) {
	repo, storage, locks := fixture()
	storage.empty = false
	if err := NewTransfer(repo, storage, locks).Execute(context.Background(), 7, "occupied"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if repo.tenant.Status != domain.StatusActive || storage.copies != 0 || storage.cleanups != 0 {
		t.Fatal("occupied destination changed source")
	}
}
func TestResolveChecksMembershipStateAndHoldsRequestLock(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		member       bool
		want         error
	}{{"active member", domain.StatusActive, true, nil}, {"nonmember", domain.StatusActive, false, domain.ErrForbidden}, {"moving", domain.StatusMoving, true, domain.ErrBusy}, {"suspended", domain.StatusSuspended, true, domain.ErrForbidden}} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _, locks := fixture()
			repo.member = tc.member
			repo.tenant.Status = tc.status
			tenant, release, err := NewResolve(repo, locks).Enter(context.Background(), 7, 42)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if tc.want != nil {
				if locks.held != 0 || tenant != nil || release != nil {
					t.Fatal("denied request retained lock")
				}
				return
			}
			if locks.held != 1 || locks.exclusive[0] {
				t.Fatal("request did not hold shared lock")
			}
			release()
			if locks.held != 0 {
				t.Fatal("request lock not released")
			}
		})
	}
}
func TestManageCannotOverrideTransferState(t *testing.T) {
	repo, storage, locks := fixture()
	repo.tenant.PendingConnection = "target"
	repo.tenant.Status = domain.StatusMoving
	if err := NewManage(repo, storage, locks).SetStatus(context.Background(), 7, domain.StatusActive); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	if locks.held != 0 {
		t.Fatal("manage retained lock")
	}
}

func TestTransferRejectsAliasedPhysicalSourceAndSharedStorage(t *testing.T) {
	for _, source := range []string{"shared", "isolated"} {
		t.Run(source, func(t *testing.T) {
			repo, storage, locks := fixture()
			repo.tenant.Connection = source
			storage.identities = map[string]string{"alias": "identity-" + source}
			if err := NewTransfer(repo, storage, locks).Execute(context.Background(), 7, "alias"); !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
			if storage.copies != 0 || repo.tenant.Status != domain.StatusActive {
				t.Fatal("aliased destination changed live tenant")
			}
		})
	}
}

// hostRepository answers FindByHost and Get from a queue, so a test can
// change the tenant between the lookup before the lock and the one under it.
type hostRepository struct {
	contracts.Repository
	answers []*domain.Tenant
	calls   int
}

func (r *hostRepository) FindByHost(context.Context, string) (*domain.Tenant, error) {
	return r.next()
}
func (r *hostRepository) Get(context.Context, uint) (*domain.Tenant, error) { return r.next() }
func (r *hostRepository) next() (*domain.Tenant, error) {
	answer := r.answers[min(r.calls, len(r.answers)-1)]
	r.calls++
	if answer == nil {
		return nil, domain.ErrNotFound
	}
	v := *answer
	return &v, nil
}

func TestEnterRechecksTheTenantUnderTheLock(t *testing.T) {
	active := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusActive}
	suspended := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusSuspended}
	moving := &domain.Tenant{ID: 7, Connection: "shared", Status: domain.StatusMoving}
	for name, tc := range map[string]struct {
		answers []*domain.Tenant
		want    error
	}{
		"unknown":            {[]*domain.Tenant{nil}, domain.ErrNotFound},
		"removed meanwhile":  {[]*domain.Tenant{active, nil}, domain.ErrNotFound},
		"suspended":          {[]*domain.Tenant{active, suspended}, domain.ErrForbidden},
		"moving":             {[]*domain.Tenant{active, moving}, domain.ErrBusy},
		"active and current": {[]*domain.Tenant{active, active}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			repo, locks := &hostRepository{answers: tc.answers}, &tenantLocks{}
			_, tenant, release, err := NewResolve(repo, locks).EnterTenant(context.Background(), 7)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if locks.held != 0 || release != nil {
					t.Fatal("failed entry kept the lock")
				}
				return
			}
			if tenant.ID != 7 || locks.held != 1 || locks.exclusive[0] || repo.calls != 2 {
				t.Fatalf("tenant %+v held %d calls %d", tenant, locks.held, repo.calls)
			}
			release()
			if locks.held != 0 {
				t.Fatal("release did not free the lock")
			}
		})
	}
}
