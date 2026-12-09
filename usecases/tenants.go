package usecases

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	coretenancy "github.com/gorazana/core/contracts/tenancy"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Deployment modes (tenancy.organisation_mode). Any other value is a
// misconfiguration: every request and every Single answers Unavailable.
const (
	ModeMulti  = "multi"
	ModeSingle = "single"
)

// Tenants implements core's tenancy.Tenants port (ADR-23 R45, R60.1): it
// lists tenants, enters the tenant of a request host with its shared
// operation lock for a request, a job or a command.
type Tenants struct {
	resolve *Resolve
	tenants contracts.Repository
	// installation is the set of normalized installation (landlord) hosts;
	// they resolve to tenant 0.
	installation map[string]bool
	// mode is the deployment mode; selection reads the persisted id of the
	// one organisation of a single deployment (0 while none is provisioned).
	mode      func() string
	selection func() uint
	// Recorder records refusals (a suspended tenant or one outside its
	// licence); Warn logs them. Both are optional.
	Recorder Recorder
	Warn     func(ctx context.Context, format string, args ...any)

	mu     sync.Mutex
	single kernelscope.TenantID

	// beforeEnter runs between the host lookup and Enter; tests move the
	// host there (ADR-23 R61.1).
	beforeEnter func(host string)
}

var _ coretenancy.Tenants = (*Tenants)(nil)

// NewTenants builds the port. installation lists the installation hosts.
func NewTenants(resolve *Resolve, tenants contracts.Repository, installation []string, mode func() string, selection func() uint) *Tenants {
	hosts := map[string]bool{}
	for _, host := range installation {
		if normalized, err := domain.NormalizeHost(host); err == nil {
			hosts[normalized] = true
		}
	}
	return &Tenants{resolve: resolve, tenants: tenants, installation: hosts, mode: mode, selection: selection}
}

// singleUnavailable is Single's error while the one organisation of a single
// deployment is not provisioned or its selection cannot be read.
func singleUnavailable() error {
	return errs.New(errs.Unavailable, "tenancy.single.unavailable", "core.errors.unavailable")
}

// Single reports a single deployment and its one organisation (R60.1). The
// selection is read until it is found, then kept for the process: a server
// started before tenant:create answers Unavailable until the organisation
// exists, and the same id afterwards.
func (t *Tenants) Single(ctx context.Context) (kernelscope.TenantID, bool, error) {
	switch t.mode() {
	case ModeMulti:
		return 0, false, nil
	case ModeSingle:
	default:
		// A selection file without single mode: fail closed, never "multi".
		return 0, true, singleUnavailable()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.single != 0 {
		return t.single, true, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, true, errs.Wrap(err, errs.Unavailable, "tenancy.single.unavailable")
	}
	id := t.selection()
	if id == 0 {
		return 0, true, singleUnavailable()
	}
	t.single = kernelscope.TenantID(id)
	return t.single, true, nil
}

// Find reads the given tenants; unknown ids are absent. Active reports a
// tenant that may be entered now (status, licence and storage state).
func (t *Tenants) Find(ctx context.Context, ids ...kernelscope.TenantID) (map[kernelscope.TenantID]coretenancy.Tenant, error) {
	out := map[kernelscope.TenantID]coretenancy.Tenant{}
	if len(ids) == 0 {
		return out, nil
	}
	plain := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id != 0 {
			plain = append(plain, uint(id))
		}
	}
	var found []domain.Tenant
	if batch, ok := t.tenants.(contracts.TenantBatch); ok {
		rows, err := batch.TenantsByID(ctx, plain...)
		if err != nil {
			return nil, unavailable(err)
		}
		found = rows
	} else {
		for _, id := range plain {
			tenant, err := t.tenants.Get(ctx, id)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, unavailable(err)
			}
			found = append(found, *tenant)
		}
	}
	now := time.Now()
	for _, tenant := range found {
		id := kernelscope.TenantID(tenant.ID)
		out[id] = coretenancy.Tenant{ID: id, Name: tenant.Name, Active: tenant.CheckAccessAt(now) == nil}
	}
	return out, nil
}

// tenantPages is the keyset listing of the tenant repository: IDsAfter
// without archived tenants, AllIDsAfter with them.
type tenantPages interface {
	IDsAfter(ctx context.Context, after uint, limit int) ([]uint, error)
	AllIDsAfter(ctx context.Context, after uint, limit int) ([]uint, error)
}

// After lists at most limit ids of tenants that are not archived, greater
// than after, in ascending order (PERF-015): the tenants work may run for
// (ADR-23 R61.5).
func (t *Tenants) After(ctx context.Context, after kernelscope.TenantID, limit int) ([]kernelscope.TenantID, error) {
	return walkTenants(ctx, t.tenants, after, limit, false)
}

// walkTenants pages tenant ids ascending after after; archived adds
// archived tenants.
func walkTenants(ctx context.Context, tenants contracts.Repository, after kernelscope.TenantID, limit int, archived bool) ([]kernelscope.TenantID, error) {
	if limit < 1 || limit > 1000 {
		return nil, errs.New(errs.Invalid, "tenancy.tenants.invalid_limit", "core.errors.invalid")
	}
	var ids []uint
	if pages, ok := tenants.(tenantPages); ok {
		page := pages.IDsAfter
		if archived {
			page = pages.AllIDsAfter
		}
		found, err := page(ctx, uint(after), limit)
		if err != nil {
			return nil, unavailable(err)
		}
		ids = found
	} else {
		all, err := tenants.List(ctx)
		if err != nil {
			return nil, unavailable(err)
		}
		slices.SortFunc(all, func(a, b domain.Tenant) int { return cmp.Compare(a.ID, b.ID) })
		for _, tenant := range all {
			if (archived || tenant.Status != domain.StatusArchived) && tenant.ID > uint(after) && len(ids) < limit {
				ids = append(ids, tenant.ID)
			}
		}
	}
	out := make([]kernelscope.TenantID, 0, len(ids))
	for _, id := range ids {
		out = append(out, kernelscope.TenantID(id))
	}
	return out, nil
}

// EnterHost maps the request's host and, for a tenant host, enters that
// tenant as Enter does (ADR-23 R61.1). An installation host returns ctx
// unchanged with a release that does nothing; an unknown host is NotFound
// and, in a single deployment, so is a host of another tenant.
//
// The host's owner is read again under the tenant's shared operation lock,
// without the miss cache. Every path that takes a host away from a tenant
// holds that tenant's exclusive lock, so a binding confirmed here stays valid
// until release. When the owner changed in between, the lock is released and
// the new owner is tried once; a second change is Unavailable
// (tenancy.host.changing).
func (t *Tenants) EnterHost(ctx context.Context, req security.Request) (context.Context, func(), error) {
	mode := t.mode()
	if mode != ModeMulti && mode != ModeSingle {
		return nil, nil, singleUnavailable()
	}
	host, err := domain.NormalizeHost(req.Host())
	if err != nil {
		return nil, nil, errs.New(errs.Invalid, "tenancy.host.invalid", "core.errors.invalid")
	}
	if t.installation[host] {
		return ctx, func() {}, nil
	}
	id, err := t.owner(ctx, mode, host, true)
	for attempt := 0; ; attempt++ {
		if err != nil {
			return nil, nil, err
		}
		if t.beforeEnter != nil {
			t.beforeEnter(host)
		}
		scoped, release, enterErr := t.Enter(ctx, id)
		if enterErr != nil {
			return nil, nil, enterErr
		}
		var current kernelscope.TenantID
		current, err = t.owner(scoped, mode, host, false)
		if err == nil && current == id {
			return scoped, release, nil
		}
		release()
		if err == nil && attempt > 0 {
			return nil, nil, errs.New(errs.Unavailable, "tenancy.host.changing", "core.errors.unavailable")
		}
		id = current
	}
}

// owner returns the tenant that owns a normalized tenant host. cached lets
// the negative-host cache answer (PERF-F15d); the read under the lock passes
// false and always reaches the repository.
func (t *Tenants) owner(ctx context.Context, mode, host string, cached bool) (kernelscope.TenantID, error) {
	var tenant *domain.Tenant
	var err error
	if cached {
		tenant, err = t.resolve.Host(ctx, host)
	} else {
		tenant, err = t.resolve.Owner(ctx, host)
	}
	if errors.Is(err, domain.ErrNotFound) {
		return 0, errs.New(errs.NotFound, "tenancy.host.unknown", "core.errors.not_found")
	}
	if err != nil {
		return 0, unavailable(err)
	}
	if mode == ModeSingle {
		id, _, err := t.Single(ctx)
		if err != nil {
			return 0, err
		}
		if uint(id) != tenant.ID {
			return 0, errs.New(errs.NotFound, "tenancy.host.unknown", "core.errors.not_found")
		}
	}
	return kernelscope.TenantID(tenant.ID), nil
}

type enteredKey struct{}

// Entered is the tenant record Enter read under the lock, for the work it
// scopes (nil outside Enter).
func Entered(ctx context.Context) (*domain.Tenant, bool) {
	if ctx == nil {
		return nil, false
	}
	tenant, ok := ctx.Value(enteredKey{}).(*domain.Tenant)
	return tenant, ok && tenant != nil
}

// EnteredKeys are the context keys Enter adds that must never reach logs.
func EnteredKeys() []any { return []any{enteredKey{}} }

// Enter checks the tenant may be used now, takes its shared operation lock
// and returns ctx with scope.Tenant set, the tenant's store selected and the
// lock's ownership. Id 0 is Invalid; an unknown tenant NotFound; a suspended
// one or one outside its licence Forbidden (recorded); a moving or restoring
// one, a full lock pool or a store outage Unavailable. release is idempotent.
func (t *Tenants) Enter(ctx context.Context, id kernelscope.TenantID) (context.Context, func(), error) {
	if id == 0 {
		return nil, nil, errs.New(errs.Invalid, "tenancy.tenant.required", "core.errors.invalid")
	}
	owned, tenant, release, err := t.resolve.EnterTenant(ctx, uint(id))
	if err != nil {
		return nil, nil, t.refused(ctx, id, err)
	}
	scoped := kernelscope.WithTenant(owned, id)
	scoped = contracts.WithStore(scoped, tenant.Connection)
	scoped = context.WithValue(scoped, enteredKey{}, tenant)
	var once sync.Once
	return scoped, func() { once.Do(release) }, nil
}

// refused classifies an Enter failure by kind (MAINT-010): the tenant's own
// state is NotFound, Forbidden or Unavailable; a lock or database failure
// keeps its cause as Unavailable. Only Forbidden is recorded (PERF-F2: an
// outage would fail the audit write too).
func (t *Tenants) refused(ctx context.Context, id kernelscope.TenantID, err error) error {
	tenant := strconv.FormatUint(uint64(id), 10)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return errs.Wrap(err, errs.NotFound, "tenancy.tenant.not_found")
	case errors.Is(err, domain.ErrForbidden):
		if t.Warn != nil {
			t.Warn(ctx, "Tenant %s was refused (tenant_unavailable, correlation %s): %v", tenant, kernelscope.From(ctx).Correlation, err)
		}
		t.Recorder.refusal(ctx, tenant, "tenant_unavailable")
		return errs.Wrap(err, errs.Forbidden, "tenancy.tenant.unavailable")
	case errors.Is(err, domain.ErrBusy), errors.Is(err, domain.ErrRestoreInProgress):
		return errs.Wrap(err, errs.Unavailable, "tenancy.tenant.busy")
	case errors.Is(err, domain.ErrLockCapacity):
		return errs.Wrap(err, errs.Unavailable, "tenancy.lock.capacity")
	}
	return unavailable(err)
}

// unavailable keeps an infrastructure failure's cause as Unavailable
// (MAINT-010); an error that already has a kind keeps it.
func unavailable(err error) error {
	var typed *errs.Error
	if errors.As(err, &typed) {
		return err
	}
	return errs.Wrap(err, errs.Unavailable, "tenancy.store.unavailable")
}

// refusal records a refused tenant (MAINT-010).
func (r Recorder) refusal(ctx context.Context, tenant, reason string) {
	if r.Writer == nil {
		return
	}
	err := r.Writer.Record(ctx, corecontracts.AuditEvent{Type: "tenancy.resolution.failed", Module: "tenancy", Action: "resolution.failed", Outcome: corecontracts.AuditDenied,
		SubjectKind: "tenant", SubjectID: tenant, Metadata: map[string]string{"reason": reason}})
	if err != nil && r.ReportFailure != nil {
		r.ReportFailure(ctx)
	}
}

// Connections answers where a named tenant connection lives, registering a
// recorded isolated database on first use (storage.Manager).
type Connections interface {
	StoreOf(ctx context.Context, connection string) (coretenancy.Store, error)
}

// Stores implements core's tenancy.Stores port (ADR-23 R45, R60.2, R60.8).
type Stores struct {
	tenants     contracts.Repository
	connections Connections
}

var _ coretenancy.Stores = (*Stores)(nil)

func NewStores(tenants contracts.Repository, connections Connections) *Stores {
	return &Stores{tenants: tenants, connections: connections}
}

// Locate answers, inside or outside Enter, the current store of every
// existing tenant, suspended and archived ones included. Inside an operation
// that selected the tenant's store (Enter, a restore or a transfer, through
// contracts.WithStore) it is that store. Otherwise a moving or restoring
// tenant is Unavailable, so a source or target store is never returned in
// the middle of such an operation; an unknown tenant is NotFound.
func (s *Stores) Locate(ctx context.Context, id kernelscope.TenantID) (coretenancy.Store, error) {
	if err := ctx.Err(); err != nil {
		return coretenancy.Store{}, errs.Wrap(err, errs.Unavailable, "tenancy.store.unavailable")
	}
	if id == 0 {
		return coretenancy.Store{}, errs.New(errs.Invalid, "tenancy.tenant.required", "core.errors.invalid")
	}
	if selected, ok := contracts.Store(ctx); ok && kernelscope.From(ctx).Tenant == id {
		return s.store(ctx, selected)
	}
	tenant, err := s.tenants.Get(ctx, uint(id))
	if errors.Is(err, domain.ErrNotFound) {
		return coretenancy.Store{}, errs.Wrap(err, errs.NotFound, "tenancy.tenant.not_found")
	}
	if err != nil {
		return coretenancy.Store{}, unavailable(err)
	}
	if tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != "" {
		return coretenancy.Store{}, errs.Wrap(domain.ErrBusy, errs.Unavailable, "tenancy.tenant.busy")
	}
	if err := checkRestore(ctx, s.tenants, tenant.ID); err != nil {
		if errors.Is(err, domain.ErrRestoreInProgress) {
			return coretenancy.Store{}, errs.Wrap(err, errs.Unavailable, "tenancy.tenant.busy")
		}
		return coretenancy.Store{}, unavailable(err)
	}
	return s.store(ctx, tenant.Connection)
}

// After lists every existing tenant Locate answers for, archived ones
// included, ids ascending after after: migrate:scoped walks it so an archived
// tenant's store keeps its schema current (ADR-23 R61.5).
func (s *Stores) After(ctx context.Context, after kernelscope.TenantID, limit int) ([]kernelscope.TenantID, error) {
	return walkTenants(ctx, s.tenants, after, limit, true)
}

func (s *Stores) store(ctx context.Context, connection string) (coretenancy.Store, error) {
	store, err := s.connections.StoreOf(ctx, connection)
	if err != nil {
		return coretenancy.Store{}, unavailable(err)
	}
	return store, nil
}
