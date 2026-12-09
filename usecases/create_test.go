package usecases

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	securityfake "github.com/gorazana/core/contracts/security/fake"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// createRepository is the landlord store of Administration.Create: tenants
// and their hosts, saved together.
type createRepository struct {
	contracts.Repository
	contracts.AdministrationRepository
	mu      sync.Mutex
	tenants map[uint]domain.Tenant
	hosts   map[string]uint
	writes  int
	// takeHost binds the host to another tenant inside CreateTenant (a
	// concurrent creation that won the unique index).
	takeHost bool
	input    contracts.TenantInput
}

func newCreateRepository() *createRepository {
	return &createRepository{tenants: map[uint]domain.Tenant{}, hosts: map[string]uint{}}
}

func (r *createRepository) CreateTenant(_ context.Context, in contracts.TenantInput, connection string) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.input = in
	if r.takeHost {
		r.hosts[in.Host] = 99
	}
	if _, taken := r.hosts[in.Host]; taken && in.Host != "" {
		// The transaction rolls the tenant back.
		return nil, domain.ErrHostTaken
	}
	r.writes++
	tenant := domain.Tenant{ID: uint(len(r.tenants) + 7), Name: in.Name, Slug: in.Slug, Status: domain.StatusActive, Connection: connection, LicenseStatus: in.LicenseStatus, Purpose: in.Purpose}
	r.tenants[tenant.ID] = tenant
	if in.Host != "" {
		r.hosts[in.Host] = tenant.ID
	}
	return &tenant, nil
}

func (r *createRepository) Tiers(context.Context) ([]domain.Tier, error) { return nil, nil }

func (r *createRepository) FindByHost(_ context.Context, host string) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.hosts[host]
	if !ok {
		return nil, domain.ErrNotFound
	}
	tenant := r.tenants[id]
	if tenant.ID == 0 {
		tenant = domain.Tenant{ID: id, Status: domain.StatusActive}
	}
	return &tenant, nil
}

func (r *createRepository) Get(_ context.Context, id uint) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tenant, ok := r.tenants[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &tenant, nil
}

// lockEvent is one acquisition or release of a lock key.
type lockEvent struct {
	key       string
	exclusive bool
	release   bool
}

// orderedLocks records acquisitions and releases, and the keys held.
type orderedLocks struct {
	mu     sync.Mutex
	events []lockEvent
	held   map[string]bool
}

func (l *orderedLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held == nil {
		l.held = map[string]bool{}
	}
	l.events = append(l.events, lockEvent{key: key, exclusive: exclusive})
	l.held[key] = exclusive
	return ctx, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.events = append(l.events, lockEvent{key: key, exclusive: exclusive, release: true})
		delete(l.held, key)
	}, nil
}

func (l *orderedLocks) holds(key string) (held, exclusive bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	exclusive, held = l.held[key]
	return held, exclusive
}

type createStorage struct{ contracts.Storage }

func (createStorage) SharedConnection() string              { return "shared" }
func (createStorage) Prepare(context.Context, string) error { return nil }

// recordingAccounts answers Invite with link or err and records what the
// tenancy locks looked like at the time.
type recordingAccounts struct {
	security.Accounts
	locks     *orderedLocks
	synced    *bool
	link      security.Link
	err       error
	invited   []security.Invitation
	scope     kernelscope.Scope
	exclusive bool
	afterSync bool
	seam      func()
}

func (a *recordingAccounts) Invite(ctx context.Context, in security.Invitation) (security.Link, error) {
	a.scope = kernelscope.From(ctx)
	_, a.exclusive = a.locks.holds(fmt.Sprintf("tenant:%d", a.scope.Tenant))
	a.afterSync = a.synced != nil && *a.synced
	a.invited = append(a.invited, in)
	if a.seam != nil {
		a.seam()
	}
	if a.err != nil {
		return security.Link{}, a.err
	}
	link := a.link
	link.Account = 42
	link.Purpose = security.LinkInvitation
	return link, nil
}

type createFixture struct {
	admin    *Administration
	repo     *createRepository
	locks    *orderedLocks
	accounts *recordingAccounts
	synced   bool
	forgot   []string
	audit    *recordingWriter
}

type recordingWriter struct {
	mu     sync.Mutex
	events []corecontracts.AuditEvent
}

func (w *recordingWriter) Record(_ context.Context, event corecontracts.AuditEvent) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, event)
	return nil
}

func newCreateFixture(t *testing.T, bound bool) *createFixture {
	t.Helper()
	f := &createFixture{repo: newCreateRepository(), locks: &orderedLocks{}, audit: &recordingWriter{}}
	f.accounts = &recordingAccounts{locks: f.locks, synced: &f.synced, link: security.Link{URL: "https://org.example.test/invitation/s3cr3t-segment", Expires: time.Now().Add(7 * 24 * time.Hour)}}
	manage := NewManage(f.repo, createStorage{}, f.locks)
	manage.SetPermissions(NewPermissions(f.repo, f.locks, func(ctx context.Context) error {
		if held, exclusive := f.locks.holds(fmt.Sprintf("tenant:%d", kernelscope.From(ctx).Tenant)); !held || !exclusive {
			return errors.New("catalogue synced without the tenant's exclusive lock")
		}
		f.synced = true
		return nil
	}))
	f.admin = NewAdministration(f.repo, manage, f.locks)
	f.admin.Recorder = Recorder{Writer: f.audit}
	f.admin.SetLandlordHosts(map[string]bool{"admin.example.test": true})
	f.admin.SetHostAdded(func(host string) { f.forgot = append(f.forgot, host) })
	var accounts security.Accounts
	if bound {
		accounts = f.accounts
	}
	owners := NewOwnerInvitation(f.repo, createStorage{}, f.locks, accounts)
	owners.Recorder = f.admin.Recorder
	f.admin.SetOwners(owners)
	return f
}

var systemCreate = kernelscope.With(context.Background(), kernelscope.Scope{Actor: kernelscope.Actor{Kind: kernelscope.System}})

func ownerInput(host string) TenantInput {
	return TenantInput{Name: "Acme", Slug: "acme", Host: host, OwnerName: "Ada Owner", OwnerEmail: "ada@example.test"}
}

// ADR-23 R62.3: every field is validated before anything is written.
func TestCreateValidatesHostAndOwnerBeforeWriting(t *testing.T) {
	for name, tc := range map[string]struct {
		in    TenantInput
		field string
	}{
		"missing host":       {TenantInput{Name: "Acme", Slug: "acme"}, "host"},
		"invalid host":       {TenantInput{Name: "Acme", Slug: "acme", Host: "not a host"}, "host"},
		"landlord host":      {TenantInput{Name: "Acme", Slug: "acme", Host: "Admin.Example.Test"}, "host"},
		"email without name": {TenantInput{Name: "Acme", Slug: "acme", Host: "org.example.test", OwnerEmail: "ada@example.test"}, "owner_name"},
		"name without email": {TenantInput{Name: "Acme", Slug: "acme", Host: "org.example.test", OwnerName: "Ada"}, "owner_email"},
		"invalid email":      {TenantInput{Name: "Acme", Slug: "acme", Host: "org.example.test", OwnerName: "Ada", OwnerEmail: "Ada <ada@example.test>"}, "owner_email"},
		"long email":         {TenantInput{Name: "Acme", Slug: "acme", Host: "org.example.test", OwnerName: "Ada", OwnerEmail: strings.Repeat("a", 250) + "@example.test"}, "owner_email"},
		"platform host":      {TenantInput{Name: "Site", Slug: "site", Purpose: domain.PurposePlatformSite, Host: "site.example.test"}, "host"},
		"platform owner":     {TenantInput{Name: "Site", Slug: "site", Purpose: domain.PurposePlatformSite, OwnerName: "Ada", OwnerEmail: "ada@example.test"}, "owner_email"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCreateFixture(t, true)
			tenant, outcome, err := f.admin.Create(systemCreate, tc.in)
			if tenant != nil || errs.KindOf(err) != errs.Invalid || !errors.Is(err, domain.ErrInvalid) || f.repo.writes != 0 || len(f.accounts.invited) != 0 || outcome.Status != OwnerNone {
				t.Fatalf("Create = %v, %+v, %v (writes %d); want Invalid and nothing written", tenant, outcome, err, f.repo.writes)
			}
			if fields := errs.From(err).Fields; len(fields) != 1 || fields[0].Path != tc.field {
				t.Fatalf("fields = %+v; want %s", fields, tc.field)
			}
		})
	}
}

// ADR-23 R62.3: a host bound to another tenant is Conflict
// tenancy.host.taken, found before the write or by the unique index.
func TestCreateRefusesATakenHost(t *testing.T) {
	f := newCreateFixture(t, true)
	f.repo.hosts["org.example.test"] = 3
	if tenant, _, err := f.admin.Create(systemCreate, ownerInput("org.example.test")); tenant != nil || !errs.Is(err, "tenancy.host.taken") || errs.KindOf(err) != errs.Conflict || f.repo.writes != 0 || f.repo.input.Name != "" {
		t.Fatalf("taken host = %v, %v; want tenancy.host.taken before the write", tenant, err)
	}
	f = newCreateFixture(t, true)
	f.repo.takeHost = true
	if tenant, _, err := f.admin.Create(systemCreate, ownerInput("org.example.test")); tenant != nil || !errs.Is(err, "tenancy.host.taken") || f.repo.writes != 0 || len(f.repo.tenants) != 0 || len(f.accounts.invited) != 0 {
		t.Fatalf("raced host = %v, %v; want tenancy.host.taken and no tenant", tenant, err)
	}
}

// ADR-23 R62.3: the tenant and its host are saved together; the catalogue
// is synced and the owner invited under the new tenant's exclusive lock,
// taken before the catalogue lock is released.
func TestCreateInvitesTheOwnerUnderTheNewTenantsExclusiveLock(t *testing.T) {
	f := newCreateFixture(t, true)
	tenant, outcome, err := f.admin.Create(systemCreate, ownerInput("Org.Example.Test"))
	if err != nil || tenant == nil {
		t.Fatalf("Create = %v, %v", tenant, err)
	}
	if f.repo.input.Host != "org.example.test" || f.repo.hosts["org.example.test"] != tenant.ID || len(f.forgot) != 1 || f.forgot[0] != "org.example.test" {
		t.Fatalf("host saved %q (forgot %v); want the normalized host saved and forgotten", f.repo.input.Host, f.forgot)
	}
	if len(f.accounts.invited) != 1 || !reflect.DeepEqual(f.accounts.invited[0], security.Invitation{Name: "Ada Owner", Email: "ada@example.test", Owner: true}) || uint(f.accounts.scope.Tenant) != tenant.ID {
		t.Fatalf("invited %+v in %+v", f.accounts.invited, f.accounts.scope)
	}
	if !f.accounts.exclusive || !f.accounts.afterSync {
		t.Fatalf("invited with exclusive=%v after sync=%v; want both", f.accounts.exclusive, f.accounts.afterSync)
	}
	want := []lockEvent{{key: "tenancy:tier-catalogue", exclusive: true}, {key: lockKey(tenant.ID), exclusive: true}}
	if len(f.locks.events) != 4 || f.locks.events[0] != want[0] || f.locks.events[1] != want[1] || !f.locks.events[2].release || !f.locks.events[3].release {
		t.Fatalf("lock events = %+v; want catalogue then tenant, both exclusive, then the releases", f.locks.events)
	}
	if outcome.Status != OwnerLink || outcome.Link == nil || outcome.Link.URL == "" || outcome.Reason != "" {
		t.Fatalf("outcome = %+v; want link", outcome)
	}
	// Audit: the creation and the invitation, never the link.
	types := []string{}
	for _, event := range f.audit.events {
		types = append(types, event.Type)
		if strings.Contains(fmt.Sprintf("%+v", event), "s3cr3t-segment") || strings.Contains(fmt.Sprintf("%+v", event), "/invitation/") {
			t.Fatalf("audit event carries the link: %+v", event)
		}
	}
	if strings.Join(types, ",") != "tenancy.tenant.created,tenancy.owner.invited" || f.audit.events[1].Metadata["account"] != "42" || f.audit.events[1].Metadata["mailed"] != "false" || f.audit.events[1].Metadata["purpose"] != "invitation" {
		t.Fatalf("audit = %+v", f.audit.events)
	}
}

// ADR-23 R62.3: the invitation's answer is reported; the tenant stays.
func TestCreateReportsTheOwnerOutcome(t *testing.T) {
	mailed := newCreateFixture(t, true)
	mailed.accounts.link.Mailed = true
	if _, outcome, err := mailed.admin.Create(systemCreate, ownerInput("org.example.test")); err != nil || outcome.Status != OwnerMailed || outcome.Link == nil {
		t.Fatalf("mailed = %+v, %v", outcome, err)
	}
	none := newCreateFixture(t, true)
	if tenant, outcome, err := none.admin.Create(systemCreate, TenantInput{Name: "Acme", Slug: "acme", Host: "org.example.test"}); err != nil || tenant == nil || outcome.Status != OwnerNone || len(none.accounts.invited) != 0 {
		t.Fatalf("no owner = %+v, %v", outcome, err)
	}
	unbound := newCreateFixture(t, false)
	if tenant, outcome, err := unbound.admin.Create(systemCreate, ownerInput("org.example.test")); err != nil || tenant == nil || outcome != (OwnerOutcome{Status: OwnerNotSent, Reason: "tenancy.accounts.unbound", Unsupported: true}) || len(unbound.repo.tenants) != 1 {
		t.Fatalf("unbound = %v, %+v, %v; want the tenant kept and not_sent", tenant, outcome, err)
	}
	for code, kind := range map[string]errs.Kind{"provider.unsupported": errs.Unsupported, "provider.email_taken": errs.Conflict, "tenancy.urls.unavailable": errs.Unavailable, "provider.invalid": errs.Invalid} {
		f := newCreateFixture(t, true)
		f.accounts.err = errs.New(kind, code, "")
		tenant, outcome, err := f.admin.Create(systemCreate, ownerInput("org.example.test"))
		if err != nil || tenant == nil || outcome != (OwnerOutcome{Status: OwnerNotSent, Reason: code, Unsupported: kind == errs.Unsupported}) || len(f.repo.tenants) != 1 {
			t.Fatalf("%s = %v, %+v, %v; want the tenant kept and not_sent", code, tenant, outcome, err)
		}
	}
}

// The tenant stays when its creation event cannot be appended.
func TestCreateKeepsCreatedTenantWhenAuditAppendFails(t *testing.T) {
	f := newCreateFixture(t, true)
	writer := &appendFailureWriter{err: errors.New("synthetic append failure")}
	reports := 0
	f.admin.Recorder = Recorder{Writer: writer, ReportFailure: func(context.Context) { reports++ }}
	ctx := kernelscope.WithActor(context.Background(), kernelscope.Actor{Kind: kernelscope.User, ID: 1})
	got, _, err := f.admin.Create(ctx, TenantInput{Name: "Synthetic tenant", Slug: "synthetic-tenant", Host: "synthetic.example.test", OperatorID: 1})
	if err != nil || got == nil || writer.calls != 1 || reports != 1 {
		t.Fatalf("creation result=%v, error=%v, append calls=%d, reports=%d", got, err, writer.calls, reports)
	}
}

// rwLocks is a reader/writer lock per key, as the PostgreSQL advisory locks.
type rwLocks struct {
	mu   sync.Mutex
	keys map[string]*sync.RWMutex
}

func (l *rwLocks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	l.mu.Lock()
	if l.keys == nil {
		l.keys = map[string]*sync.RWMutex{}
	}
	lock := l.keys[key]
	if lock == nil {
		lock = &sync.RWMutex{}
		l.keys[key] = lock
	}
	l.mu.Unlock()
	if exclusive {
		lock.Lock()
		return ctx, sync.OnceFunc(lock.Unlock), nil
	}
	lock.RLock()
	return ctx, sync.OnceFunc(lock.RUnlock), nil
}

// ADR-23 R62.3: a request for the new host started during the invitation
// enters the tenant only once Create has returned.
func TestEnterHostOnANewHostWaitsForCreate(t *testing.T) {
	repo := newCreateRepository()
	locks := &rwLocks{}
	manage := NewManage(repo, createStorage{}, locks)
	admin := NewAdministration(repo, manage, locks)
	tenants := NewTenants(NewResolve(repo, locks), repo, nil, func() string { return ModeMulti }, func() uint { return 0 })
	entered := make(chan error, 1)
	early := false
	accounts := &recordingAccounts{locks: &orderedLocks{}, seam: func() {
		go func() {
			_, release, err := tenants.EnterHost(context.Background(), &securityfake.Request{HostName: "org.example.test"})
			if err == nil {
				release()
			}
			entered <- err
		}()
		select {
		case <-entered:
			early = true
		case <-time.After(100 * time.Millisecond):
		}
	}}
	admin.SetOwners(NewOwnerInvitation(repo, createStorage{}, locks, accounts))
	tenant, outcome, err := admin.Create(systemCreate, ownerInput("org.example.test"))
	if err != nil || tenant == nil || outcome.Status != OwnerLink || early {
		t.Fatalf("Create = %v, %+v, %v (entered during the invitation: %v)", tenant, outcome, err, early)
	}
	select {
	case err := <-entered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("EnterHost did not enter the new tenant after Create returned")
	}
}
