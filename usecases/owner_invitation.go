package usecases

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// OwnerInvitation invites a tenant's owner through security.accounts in the
// tenant's scope (ADR-23 R43). The provider creates the account with owner
// standing and sends its own invitation; no password crosses the port, and
// owner recovery is the provider's own password reset.
type OwnerInvitation struct {
	tenants     contracts.Repository
	storage     contracts.Storage
	locks       contracts.Locks
	accounts    func() security.Accounts
	permissions *Permissions
}

// NewOwnerInvitation takes the bound security.accounts; nil means the
// provider cannot invite (every Invite is errs.Unsupported).
func NewOwnerInvitation(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks, accounts security.Accounts) *OwnerInvitation {
	return NewOwnerInvitationResolving(tenants, storage, locks, func() security.Accounts { return accounts })
}

// NewOwnerInvitationResolving is NewOwnerInvitation with security.accounts
// resolved at call time (ADR-23 R59.8.1): accounts returns nil while the
// capability is not bound.
func NewOwnerInvitationResolving(tenants contracts.Repository, storage contracts.Storage, locks contracts.Locks, accounts func() security.Accounts) *OwnerInvitation {
	if accounts == nil {
		accounts = func() security.Accounts { return nil }
	}
	return &OwnerInvitation{tenants: tenants, storage: storage, locks: locks, accounts: accounts}
}

// SetPermissions syncs the tenant's catalogue after each invitation.
func (a *OwnerInvitation) SetPermissions(permissions *Permissions) { a.permissions = permissions }

// Available reports whether an identity provider that may invite is bound.
// Whether it invites in a realm is known only from Invite (errs.Unsupported).
func (a *OwnerInvitation) Available() bool {
	return a != nil && a.accounts != nil && a.accounts() != nil
}

// ErrOwnerNotInvited reports a tenant created without its owner invitation:
// the tenant stays, and the joined error says why (errs.Unsupported,
// errs.Conflict for an email already in the tenant, ...).
var ErrOwnerNotInvited = errors.New("the tenant was created but no owner invitation was sent")

// Invite asks the identity provider for an owner account in the tenant
// under its exclusive operation lock. The platform-site tenant has no tenant
// accounts. A provider that cannot invite answers errs.Unsupported; an email
// already in the tenant is errs.Conflict and the existing account is not
// changed.
func (a *OwnerInvitation) Invite(ctx context.Context, id uint, name, email string) (kernelscope.ActorID, error) {
	var accounts security.Accounts
	if a.accounts != nil {
		accounts = a.accounts()
	}
	if accounts == nil {
		return 0, errs.New(errs.Unsupported, "tenancy.owner.invitations_unsupported", "tenancy.owner_invitation_unavailable")
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return 0, err
	}
	defer release()
	if err := checkRestore(ctx, a.tenants, id); err != nil {
		return 0, err
	}
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	if tenant.PlatformSite() {
		return 0, domain.ErrPlatformSite
	}
	if err := tenant.CheckAccessAt(time.Now()); err != nil {
		return 0, err
	}
	if err := a.storage.Migrate(ctx, tenant.Connection); err != nil {
		return 0, err
	}
	owner, err := accounts.Invite(tenantScope(ctx, tenant), security.Invitation{Name: name, Email: email, Owner: true})
	if err != nil {
		return owner, err
	}
	if err := a.permissions.locked(ctx, tenant); err != nil {
		return owner, fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	return owner, nil
}
