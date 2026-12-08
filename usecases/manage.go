package usecases

import (
	"context"
	"errors"
	"fmt"
	corecontracts "github.com/gorazana/core/contracts"
	coredomain "github.com/gorazana/core/domain"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type singleProvisionKey struct{}

// WithSingleProvision is used only by the trusted installer command after validating the sole organisation and acquiring its deployment lock.
func WithSingleProvision(ctx context.Context) context.Context {
	return context.WithValue(ctx, singleProvisionKey{}, true)
}

type Manage struct {
	SingleDeployment bool
	Recorder
	tenants contracts.Repository
	storage contracts.Storage
	locks   contracts.Locks
	// permissions syncs the new tenant's permission catalogue at creation.
	permissions *Permissions
	// hostAdded is told about every host AddDomain tried to add, so a
	// cached unknown-host answer is dropped (PERF-F15d).
	hostAdded func(host string)
}

// SetHostAdded registers the callback AddDomain calls with the host it
// tried to add, whatever the outcome (Resolve.ForgetHost).
func (a *Manage) SetHostAdded(fn func(host string)) { a.hostAdded = fn }

func NewManage(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks) *Manage {
	return &Manage{tenants: tenants, storage: storage, locks: locks}
}

// SetPermissions makes tenant creation sync every installed module's
// permissions into the new tenant's catalogue (UX-01, ADR-23 R42).
func (a *Manage) SetPermissions(permissions *Permissions) { a.permissions = permissions }

// ErrPermissionsNotInstalled reports that a tenant (or its owner invitation)
// was created but its permission catalogue was not synced. What was created
// stays; inviting the owner or `tenant:permissions` syncs it again.
var ErrPermissionsNotInstalled = errors.New("the tenant's permissions were not installed; run tenant:permissions")

// installPermissions runs after a tenant was created and its store migrated.
// An owner holds every permission synced before or after their invitation.
func (a *Manage) installPermissions(ctx context.Context, tenant *domain.Tenant) error {
	if a.permissions == nil || tenant == nil {
		return nil
	}
	if err := a.permissions.Execute(ctx, tenant.ID); err != nil {
		return fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	return nil
}
func (a *Manage) Create(ctx context.Context, name, slug string, ownerID uint) (*domain.Tenant, error) {
	if a.SingleDeployment && ctx.Value(singleProvisionKey{}) != true {
		return nil, domain.ErrForbidden
	}
	name = coredomain.CleanName(name)
	slug, err := domain.NormalizeSlug(slug)
	if err != nil || name == "" || len(name) > 200 {
		return nil, domain.ErrInvalid
	}
	if err = creator(ctx, ownerID); err != nil {
		return nil, err
	}
	connection := a.storage.SharedConnection()
	if err = a.storage.Prepare(ctx, connection); err != nil {
		return nil, err
	}
	tenant, err := a.tenants.Create(ctx, name, slug, connection, ownerID)
	id := uint(0)
	if tenant != nil {
		id = tenant.ID
	}
	if err = a.done(ctx, "tenant.created", "tenant", id, name, err, after(map[string]any{"name": name, "slug": slug}), nil); err != nil {
		return tenant, err
	}
	return tenant, a.installPermissions(ctx, tenant)
}
func (a *Manage) List(ctx context.Context) ([]domain.Tenant, error) { return a.tenants.List(ctx) }
func (a *Manage) ListForUser(ctx context.Context, userID uint) ([]domain.Tenant, error) {
	return a.tenants.ListForUser(ctx, userID)
}
func (a *Manage) Get(ctx context.Context, id uint) (*domain.Tenant, error) {
	return a.tenants.Get(ctx, id)
}
func (a *Manage) writable(ctx context.Context, id uint, fn func() error) error {
	return a.writableState(ctx, id, false, fn)
}
func (a *Manage) writableState(ctx context.Context, id uint, allowArchived bool, fn func() error) error {
	if id == 0 {
		return domain.ErrInvalid
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return err
	}
	defer release()
	if err := checkRestore(ctx, a.tenants, id); err != nil {
		return err
	}
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != "" {
		return domain.ErrBusy
	}
	if !allowArchived && (tenant.Status == domain.StatusArchived || tenant.ArchivedAt != nil) {
		return domain.ErrForbidden
	}
	return fn()
}
func (a *Manage) AddDomain(ctx context.Context, id uint, host string) error {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return err
	}
	err = a.done(ctx, "domain.added", "tenant", id, host, a.writable(ctx, id, func() error {
		// The platform-site tenant is served on the landlord hosts only.
		if err := a.protect(ctx, id); err != nil {
			return err
		}
		return a.tenants.AddDomain(ctx, id, host)
	}), after(map[string]any{"host": host}), nil)
	// Also after a failure: the insert may have committed before an error
	// (an audit failure), and dropping a cached miss is harmless.
	if a.hostAdded != nil {
		a.hostAdded(host)
	}
	return err
}

// Domains lists tenants' domains (host order) with their primary flag.
func (a *Manage) Domains(ctx context.Context, ids ...uint) (map[uint][]domain.Domain, error) {
	return a.tenants.Domains(ctx, ids...)
}

// MakePrimaryDomain switches the tenant's canonical host to one of its own
// domains, rechecked under the tenant operation lock like other domain changes.
func (a *Manage) MakePrimaryDomain(ctx context.Context, id uint, host string) error {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return err
	}
	previous := ""
	err = a.writable(ctx, id, func() error {
		if err := a.protect(ctx, id); err != nil {
			return err
		}
		domains, err := a.tenants.Domains(ctx, id)
		if err != nil {
			return err
		}
		if err = domain.CheckMakePrimary(domains[id], host); err != nil {
			return err
		}
		previous = domain.PrimaryHost(domains[id])
		return a.tenants.SetPrimaryDomain(ctx, id, host)
	})
	return a.done(ctx, "domain.primary_changed", "tenant", id, host, err, []corecontracts.AuditChange{{Field: "primary_domain", Before: previous, After: host}}, nil)
}
func (a *Manage) AddMember(ctx context.Context, id, userID uint) error {
	if userID == 0 {
		return domain.ErrInvalid
	}
	return a.done(ctx, "member.added", "tenant", id, "", a.writable(ctx, id, func() error { return a.tenants.AddMember(ctx, id, userID) }), nil, map[string]string{"user_id": fmt.Sprint(userID)})
}
func (a *Manage) SetStatus(ctx context.Context, id uint, status string) error {
	if status != domain.StatusActive && status != domain.StatusSuspended {
		return domain.ErrInvalid
	}
	return a.done(ctx, "tenant.status_changed", "tenant", id, "", a.writable(ctx, id, func() error {
		if status == domain.StatusSuspended {
			if err := a.protect(ctx, id); err != nil {
				return err
			}
		}
		return a.tenants.SetStatus(ctx, id, status)
	}), after(map[string]any{"status": status}), nil)
}

// protect refuses taking the reserved platform-site tenant out of service
// (archiving or suspending it) and giving it domains: the landlord hosts
// serve its public site.
// Callers hold the tenant's exclusive operation lock.
func (a *Manage) protect(ctx context.Context, id uint) error {
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return err
	}
	if tenant.PlatformSite() {
		return domain.ErrPlatformSite
	}
	return nil
}
