package usecases

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// OwnerInvitation is the people tab's owner use case (ADR-23 R43, R62.4):
// it invites a tenant's owner and issues, renews and withdraws the owner's
// one-time links through security.accounts in the tenant's scope, under the
// tenant's exclusive operation lock. The caller has checked authz
// (tenancy.owners.manage). No password crosses the port; a link is returned
// once to the caller and never stored, logged or audited here.
type OwnerInvitation struct {
	Recorder
	tenants     contracts.Repository
	storage     contracts.Storage
	locks       contracts.Locks
	accounts    func() security.Accounts
	permissions *Permissions
}

// NewOwnerInvitation takes the bound security.accounts; nil means the
// provider cannot invite (every action is errs.Unsupported).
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
// Whether it invites in a realm is known only from its answers
// (errs.Unsupported).
func (a *OwnerInvitation) Available() bool {
	return a != nil && a.accounts != nil && a.accounts() != nil
}

// errAccountsUnbound answers every owner action while security.accounts is
// not bound (ADR-23 R59.8.1, R62.3).
func errAccountsUnbound() error {
	return errs.New(errs.Unsupported, "tenancy.accounts.unbound", "tenancy.owner_invitation_unavailable")
}

// errNotOwner refuses a link action on an account that is not an owner of
// the tenant in the expected state: an operator recovers owners only
// (ADR-23 R62.4).
func errNotOwner() error {
	return errs.New(errs.Invalid, "tenancy.owner.not_owner", "tenancy.not_an_active_owner").With(errs.Field{Path: "owner_email", Code: "tenancy.owner.not_owner", Message: "tenancy.not_an_active_owner"})
}

func (a *OwnerInvitation) bound() (security.Accounts, error) {
	var accounts security.Accounts
	if a != nil && a.accounts != nil {
		accounts = a.accounts()
	}
	if accounts == nil {
		return nil, errAccountsUnbound()
	}
	return accounts, nil
}

// IssuedLink is a link just issued to an owner, with the owner it is for.
type IssuedLink struct {
	security.Link
	Name, Email string
}

// OwnerLinks are a tenant's pending owner links, without their secrets.
type OwnerLinks struct {
	Invitations []security.PendingLink
	Resets      []security.PendingLink
}

// Pending lists the tenant's pending owner invitations and owner reset
// links (security.Accounts.Pending filtered on Owner). It never carries a
// link.
func (a *OwnerInvitation) Pending(ctx context.Context, id uint) (OwnerLinks, error) {
	var out OwnerLinks
	accounts, err := a.bound()
	if err != nil {
		return out, err
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), false)
	if err != nil {
		return out, err
	}
	defer release()
	tenant, err := a.ownerTenant(ctx, id)
	if err != nil {
		return out, err
	}
	scoped := tenantScope(ctx, tenant)
	for _, list := range []struct {
		purpose security.LinkPurpose
		into    *[]security.PendingLink
	}{{security.LinkInvitation, &out.Invitations}, {security.LinkReset, &out.Resets}} {
		pending, err := accounts.Pending(scoped, list.purpose)
		if err != nil {
			return OwnerLinks{}, err
		}
		*list.into = []security.PendingLink{}
		for _, link := range pending {
			if link.Owner {
				*list.into = append(*list.into, link)
			}
		}
	}
	return out, nil
}

// Invite asks the identity provider for an owner account in the tenant
// under its exclusive operation lock and returns the first invitation link
// once. The platform-site tenant has no tenant accounts. A provider that
// cannot invite answers errs.Unsupported; an email already in the tenant is
// errs.Conflict and the existing account is not changed.
func (a *OwnerInvitation) Invite(ctx context.Context, id uint, name, email string) (security.Link, error) {
	link, _, err := a.invite(ctx, id, name, email, false)
	a.audit(ctx, "owner.invited", id, link, security.LinkInvitation, err)
	return link, err
}

// InviteIfAbsent is Invite for a rerun of tenant:create (ADR-23 R62.3): it
// invites only when the tenant has no account with this email, and
// otherwise reports that one exists and changes nothing.
func (a *OwnerInvitation) InviteIfAbsent(ctx context.Context, id uint, name, email string) (security.Link, bool, error) {
	link, exists, err := a.invite(ctx, id, name, email, true)
	if !exists {
		a.audit(ctx, "owner.invited", id, link, security.LinkInvitation, err)
	}
	return link, exists, err
}

func (a *OwnerInvitation) invite(ctx context.Context, id uint, name, email string, ifAbsent bool) (security.Link, bool, error) {
	accounts, err := a.bound()
	if err != nil {
		return security.Link{}, false, err
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return security.Link{}, false, err
	}
	defer release()
	tenant, err := a.ownerTenant(ctx, id)
	if err != nil {
		return security.Link{}, false, err
	}
	if err := a.storage.Prepare(ctx, tenant.Connection); err != nil {
		return security.Link{}, false, err
	}
	if ifAbsent {
		if _, found, err := accounts.ByEmail(tenantScope(ctx, tenant), email); err != nil || found {
			return security.Link{}, found, err
		}
	}
	link, err := a.inviteLocked(ctx, tenant, name, email)
	if err != nil {
		return link, false, err
	}
	if err := a.permissions.locked(ctx, tenant); err != nil {
		return link, false, fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	return link, false, nil
}

// inviteLocked invites the owner of tenant, whose exclusive operation lock
// the caller holds and whose store is prepared (Administration.Create,
// ADR-23 R62.3 step 3b).
func (a *OwnerInvitation) inviteLocked(ctx context.Context, tenant *domain.Tenant, name, email string) (security.Link, error) {
	accounts, err := a.bound()
	if err != nil {
		return security.Link{}, err
	}
	if tenant.PlatformSite() {
		return security.Link{}, domain.ErrPlatformSite
	}
	if err := tenant.CheckAccessAt(time.Now()); err != nil {
		return security.Link{}, err
	}
	return accounts.Invite(tenantScope(ctx, tenant), security.Invitation{Name: name, Email: email, Owner: true})
}

// Renew issues a new invitation link for a pending owner invitation; every
// earlier link of that invitation stops working.
func (a *OwnerInvitation) Renew(ctx context.Context, id uint, account kernelscope.ActorID) (IssuedLink, error) {
	link, err := a.link(ctx, id, account, security.LinkInvitation, false)
	a.audit(ctx, "owner.link_issued", id, link.Link, security.LinkInvitation, err)
	return link, err
}

// Withdraw withdraws a pending owner invitation: the provider deletes the
// invited account with its owner standing.
func (a *OwnerInvitation) Withdraw(ctx context.Context, id uint, account kernelscope.ActorID) error {
	link, err := a.link(ctx, id, account, security.LinkInvitation, true)
	a.audit(ctx, "owner.link_revoked", id, link.Link, security.LinkInvitation, err)
	return err
}

// SendReset issues a password reset link for the active owner with this
// email; any other address is errs.Invalid (field owner_email).
func (a *OwnerInvitation) SendReset(ctx context.Context, id uint, email string) (IssuedLink, error) {
	link, err := a.sendReset(ctx, id, email)
	a.audit(ctx, "owner.reset_link_issued", id, link.Link, security.LinkReset, err)
	return link, err
}

func (a *OwnerInvitation) sendReset(ctx context.Context, id uint, email string) (IssuedLink, error) {
	accounts, err := a.bound()
	if err != nil {
		return IssuedLink{}, err
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return IssuedLink{}, err
	}
	defer release()
	tenant, err := a.ownerTenant(ctx, id)
	if err != nil {
		return IssuedLink{}, err
	}
	scoped := tenantScope(ctx, tenant)
	account, found, err := accounts.ByEmail(scoped, email)
	if err != nil {
		return IssuedLink{}, err
	}
	if !found || !account.Active || !account.Owner {
		return IssuedLink{}, errNotOwner()
	}
	link, err := accounts.Link(scoped, security.LinkRequest{Account: account.ID, Purpose: security.LinkReset})
	return IssuedLink{Link: link, Name: account.Name, Email: account.Email}, err
}

// CancelReset withdraws an owner's pending reset links.
func (a *OwnerInvitation) CancelReset(ctx context.Context, id uint, account kernelscope.ActorID) error {
	link, err := a.link(ctx, id, account, security.LinkReset, true)
	a.audit(ctx, "owner.link_revoked", id, link.Link, security.LinkReset, err)
	return err
}

// link issues or revokes one owner's link. The account must be an owner of
// the tenant: invited for an invitation, active for a reset.
func (a *OwnerInvitation) link(ctx context.Context, id uint, account kernelscope.ActorID, purpose security.LinkPurpose, revoke bool) (IssuedLink, error) {
	accounts, err := a.bound()
	if err != nil {
		return IssuedLink{}, err
	}
	if account == 0 {
		return IssuedLink{}, domain.ErrInvalid
	}
	ctx, release, err := a.locks.Acquire(ctx, lockKey(id), true)
	if err != nil {
		return IssuedLink{}, err
	}
	defer release()
	tenant, err := a.ownerTenant(ctx, id)
	if err != nil {
		return IssuedLink{}, err
	}
	scoped := tenantScope(ctx, tenant)
	found, err := accounts.Find(scoped, account)
	if err != nil {
		return IssuedLink{}, err
	}
	target, ok := found[account]
	if !ok {
		return IssuedLink{}, errs.New(errs.NotFound, "tenancy.owner.not_found", "core.errors.not_found")
	}
	if !target.Owner || target.Active != (purpose == security.LinkReset) {
		return IssuedLink{}, errNotOwner()
	}
	link, err := accounts.Link(scoped, security.LinkRequest{Account: account, Purpose: purpose, Revoke: revoke})
	return IssuedLink{Link: link, Name: target.Name, Email: target.Email}, err
}

// ownerTenant reads a tenant whose owners may be managed: not restoring,
// not the platform site, not archived, and enterable today. The caller
// holds its operation lock.
func (a *OwnerInvitation) ownerTenant(ctx context.Context, id uint) (*domain.Tenant, error) {
	if err := checkRestore(ctx, a.tenants, id); err != nil {
		return nil, err
	}
	tenant, err := a.tenants.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if tenant.PlatformSite() {
		return nil, domain.ErrPlatformSite
	}
	if tenant.Status == domain.StatusArchived || tenant.ArchivedAt != nil {
		return nil, domain.ErrForbidden
	}
	if err := tenant.CheckAccessAt(time.Now()); err != nil {
		return nil, err
	}
	return tenant, nil
}

// audit records an owner action in the installation audit (ADR-23 R62.5):
// subject the tenant, metadata the account, purpose and whether the
// provider mailed the link. Never the link, its URL or a password.
func (a *OwnerInvitation) audit(ctx context.Context, action string, id uint, link security.Link, purpose security.LinkPurpose, err error) {
	if a == nil {
		return
	}
	_ = a.done(ctx, action, "tenant", id, "", err, nil, ownerMetadata(link, purpose))
}

func ownerMetadata(link security.Link, purpose security.LinkPurpose) map[string]string {
	metadata := map[string]string{"purpose": string(purpose), "mailed": strconv.FormatBool(link.Mailed)}
	if link.Account != 0 {
		metadata["account"] = strconv.FormatUint(uint64(link.Account), 10)
	}
	return metadata
}
