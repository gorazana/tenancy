package workspace

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

type shellTenantsRepository struct {
	contracts.Repository
	byUser     map[uint][]domain.Tenant
	domains    map[uint][]domain.Domain
	current    *domain.Tenant
	listedUser uint
	domainIDs  []uint
	listErr    error
	domainsErr error
}

func (r *shellTenantsRepository) ListForUser(_ context.Context, userID uint) ([]domain.Tenant, error) {
	r.listedUser = userID
	return r.byUser[userID], r.listErr
}

func (r *shellTenantsRepository) Get(_ context.Context, id uint) (*domain.Tenant, error) {
	if r.current == nil || id != r.current.ID {
		return nil, domain.ErrNotFound
	}
	return r.current, nil
}

func (r *shellTenantsRepository) Domains(_ context.Context, ids ...uint) (map[uint][]domain.Domain, error) {
	r.domainIDs = append([]uint{}, ids...)
	return r.domains, r.domainsErr
}

func tenantDirectory(r *shellTenantsRepository) *Tenants {
	return NewTenants(usecases.NewManage(r, nil, nil), nil, domain.PublicOriginConfig{AppURL: "https://platform.example.test", Secure: true})
}

func TestSwitcherListsOnlyExplicitlyAssociatedPrimaryHosts(t *testing.T) {
	for _, count := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := &shellTenantsRepository{byUser: map[uint][]domain.Tenant{}, domains: map[uint][]domain.Domain{}}
			for i := 1; i <= count; i++ {
				id := uint(i)
				r.byUser[42] = append(r.byUser[42], domain.Tenant{ID: id, Name: fmt.Sprintf("Tenant %d", i), Status: domain.StatusActive})
				r.domains[id] = []domain.Domain{{Host: fmt.Sprintf("alias%d.example.test", i)}, {Host: fmt.Sprintf("primary%d.example.test", i), Primary: true}}
			}
			got, err := tenantDirectory(r).ForUser(context.Background(), 42)
			if err != nil || len(got) != count || r.listedUser != 42 {
				t.Fatalf("list = %#v, %v; user = %d", got, err, r.listedUser)
			}
			for i, tenant := range got {
				want := corecontracts.WorkspaceTenant{ID: uint(i + 1), Name: fmt.Sprintf("Tenant %d", i+1), Href: fmt.Sprintf("https://primary%d.example.test/dashboard", i+1)}
				if tenant != want {
					t.Fatalf("tenant = %#v, want %#v", tenant, want)
				}
			}
			// Being a landlord operator alone grants no tenant association.
			got, err = tenantDirectory(r).ForUser(context.Background(), 99)
			if err != nil || len(got) != 0 {
				t.Fatalf("unassociated operator = %#v, %v", got, err)
			}
		})
	}
}

func TestSwitcherOmitsUnavailableTenantsAndMissingPrimaryDomains(t *testing.T) {
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	cases := []domain.Tenant{
		{ID: 1, Status: domain.StatusActive},
		{ID: 2, Status: domain.StatusSuspended},
		{ID: 3, Status: domain.StatusMoving},
		{ID: 4, Status: domain.StatusArchived},
		{ID: 5, Status: domain.StatusActive, LicenseStatus: domain.LicenseExpired},
		{ID: 6, Status: domain.StatusActive, LicenseStartsAt: &future},
		{ID: 7, Status: domain.StatusActive, LicenseEndsAt: &past},
		{ID: 8, Status: domain.StatusActive, TierCode: "inactive", TierActive: false},
		{ID: 9, Status: domain.StatusActive, PendingConnection: "pending"},
		{ID: 10, Status: domain.StatusActive, CleanupConnection: "cleanup"},
		{ID: 11, Status: domain.StatusActive, ArchivedAt: &past},
		{ID: 12, Status: domain.StatusActive},
		{ID: 13, Status: domain.StatusActive},
		{ID: 14, Status: domain.StatusActive},
	}
	r := &shellTenantsRepository{byUser: map[uint][]domain.Tenant{42: cases}, domains: map[uint][]domain.Domain{}}
	for _, tenant := range cases {
		r.domains[tenant.ID] = []domain.Domain{{Host: "north.example.test", Primary: true}}
	}
	r.domains[12] = nil
	r.domains[13] = []domain.Domain{{Host: "alias.example.test"}}
	r.domains[14] = []domain.Domain{{Host: "evil.example/path", Primary: true}}
	got, err := tenantDirectory(r).ForUser(context.Background(), 42)
	if err != nil || len(got) != 1 || got[0].ID != 1 || got[0].Href != "https://north.example.test/dashboard" {
		t.Fatalf("available list = %#v, %v", got, err)
	}
	if !reflect.DeepEqual(r.domainIDs, []uint{1, 12, 13, 14}) {
		t.Fatalf("domains must be read once for eligible associations only: %#v", r.domainIDs)
	}
}

func TestSwitcherUsesOnlyTheConfiguredPublicSchemeAndPort(t *testing.T) {
	for _, tc := range []struct {
		appURL string
		secure bool
		want   string
	}{
		{"http://127.0.0.1:3000/platform?ignored=1", false, "http://north.localhost:3000/dashboard"},
		{"http://127.0.0.1:80", false, "http://north.localhost/dashboard"},
		{"https://platform.example.test:443", false, "https://north.localhost/dashboard"},
		{"https://platform.example.test:8443", true, "https://north.localhost:8443/dashboard"},
		{"http://platform.example.test:80", true, "https://north.localhost/dashboard"},
	} {
		r := &shellTenantsRepository{byUser: map[uint][]domain.Tenant{42: {{ID: 7, Name: "North", Status: domain.StatusActive}}}, domains: map[uint][]domain.Domain{7: {{Host: "north.localhost", Primary: true}}}}
		directory := NewTenants(usecases.NewManage(r, nil, nil), nil, domain.PublicOriginConfig{AppURL: tc.appURL, Secure: tc.secure})
		got, err := directory.ForUser(context.Background(), 42)
		if err != nil || len(got) != 1 || got[0].Href != tc.want {
			t.Fatalf("configured destination %s: %#v, %v", tc.appURL, got, err)
		}
	}
	for _, appURL := range []string{"", "//platform.example.test", "ftp://platform.example.test", "https://operator:secret@platform.example.test", "http://platform.example.test:99999"} {
		directory := NewTenants(nil, nil, domain.PublicOriginConfig{AppURL: appURL})
		if got, err := directory.ForUser(context.Background(), 42); errs.KindOf(err) != errs.Unavailable || len(got) != 0 {
			t.Fatal("invalid deployment origin exposed tenant destinations")
		}
	}
}

func TestSwitcherLocalDevelopmentPortNeverLeaksIntoProductionDestinations(t *testing.T) {
	for _, tc := range []struct{ name, appURL, environment, host, want string }{
		{"env example defaults", "http://localhost", "local", "north.localhost", "http://north.localhost:3000/dashboard"},
		{"loopback dev", "http://127.0.0.1", "local", "north.localhost", "http://north.localhost:3000/dashboard"},
		{"explicit local proxy port", "http://localhost:80", "local", "north.localhost", "http://north.localhost/dashboard"},
		{"production public origin", "https://platform.example.test", "production", "north.example.test", "https://north.example.test/dashboard"},
		{"production loopback origin", "http://localhost", "production", "north.localhost", "http://north.localhost/dashboard"},
		{"staging listener", "https://platform.example.test", "staging", "north.example.test", "https://north.example.test/dashboard"},
		{"public tenant in local mode", "http://localhost", "local", "north.example.test", "http://north.example.test/dashboard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &shellTenantsRepository{byUser: map[uint][]domain.Tenant{42: {{ID: 7, Name: "North", Status: domain.StatusActive}}}, domains: map[uint][]domain.Domain{7: {{Host: tc.host, Primary: true}}}}
			directory := NewTenants(usecases.NewManage(r, nil, nil), nil, domain.PublicOriginConfig{AppURL: tc.appURL, Environment: tc.environment, LocalPort: "3000"})
			got, err := directory.ForUser(context.Background(), 42)
			if err != nil || len(got) != 1 || got[0].Href != tc.want {
				t.Fatalf("destination = %#v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestSwitcherTenantAccountNeverUsesItsIDAsALandlordIdentity(t *testing.T) {
	r := &shellTenantsRepository{
		current: &domain.Tenant{ID: 7, Name: "Northwind", Status: domain.StatusActive},
		byUser:  map[uint][]domain.Tenant{42: {{ID: 99, Name: "Other tenant", Status: domain.StatusActive}}},
	}
	ctx := contracts.WithStore(kernelscope.WithTenant(context.Background(), kernelscope.TenantID(7)), "tenant_store")
	got, err := tenantDirectory(r).ForUser(ctx, 42)
	want := []corecontracts.WorkspaceTenant{{ID: 7, Name: "Northwind", Current: true}}
	if err != nil || !reflect.DeepEqual(got, want) || r.listedUser != 0 || r.domainIDs != nil {
		t.Fatalf("tenant account = %#v, %v; landlord lookup = %d, %#v", got, err, r.listedUser, r.domainIDs)
	}
	store, _ := contracts.Store(ctx)
	if scope := kernelscope.From(ctx); uint(scope.Tenant) != 7 || store != "tenant_store" {
		t.Fatal("listing changed the tenant scope")
	}
}

func TestSwitcherFailsClosedWhenDirectoryReadsFail(t *testing.T) {
	failure := errors.New("unavailable")
	for _, r := range []*shellTenantsRepository{
		{listErr: failure},
		{byUser: map[uint][]domain.Tenant{42: {{ID: 1, Status: domain.StatusActive}}}, domainsErr: failure},
	} {
		got, err := tenantDirectory(r).ForUser(context.Background(), 42)
		if !errors.Is(err, failure) || len(got) != 0 {
			t.Fatalf("failed directory exposed destinations: %#v, %v", got, err)
		}
	}
}
