package usecases

import (
	"context"
	"errors"
	"testing"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

type invitationLock struct{ held bool }

func (l *invitationLock) Acquire(ctx context.Context, _ string, exclusive bool) (context.Context, func(), error) {
	if !exclusive {
		return nil, nil, errors.New("owner invitations require an exclusive lock")
	}
	l.held = true
	return ctx, func() { l.held = false }, nil
}

type invitationStorage struct{ contracts.Storage }

func (invitationStorage) Prepare(context.Context, string) error { return nil }

type invitationAccounts struct {
	security.Accounts
	invited bool
	err     error
	lock    *invitationLock
	scope   kernelscope.Scope
	store   string
	input   security.Invitation
}

func (a *invitationAccounts) Invite(ctx context.Context, in security.Invitation) (kernelscope.ActorID, error) {
	if !a.lock.held {
		return 0, errors.New("tenant lock was released before inviting")
	}
	if a.err != nil {
		return 0, a.err
	}
	a.scope = kernelscope.From(ctx)
	a.store, _ = contracts.Store(ctx)
	a.input = in
	a.invited = true
	return 42, nil
}

func TestOwnerInvitationUsesLockedTenantScopeAsOwner(t *testing.T) {
	locks := &invitationLock{}
	accounts := &invitationAccounts{lock: locks}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "isolated"}}
	op := NewOwnerInvitation(repo, invitationStorage{}, locks, accounts)
	id, err := op.Invite(context.Background(), 7, "Ada", "ada@example.test")
	want := security.Invitation{Name: "Ada", Email: "ada@example.test", Owner: true}
	if err != nil || id != 42 || !accounts.invited || uint(accounts.scope.Tenant) != 7 || accounts.store != "isolated" || accounts.input.Name != want.Name || accounts.input.Email != want.Email || !accounts.input.Owner || len(accounts.input.Grant) != 0 || locks.held {
		t.Fatalf("invitation: %d, %v, %#v, lock=%v", id, err, accounts, locks.held)
	}
}

func TestOwnerInvitationRejectsUnsupportedProvidersAndTenants(t *testing.T) {
	locks := &invitationLock{}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "shared"}}
	if _, err := NewOwnerInvitation(repo, invitationStorage{}, locks, nil).Invite(context.Background(), 7, "Ada", "ada@example.test"); errs.KindOf(err) != errs.Unsupported || locks.held {
		t.Fatalf("unbound accounts invitation: %v", err)
	}
	accounts := &invitationAccounts{lock: locks, err: errs.New(errs.Unsupported, "fixture.unsupported", "fixture")}
	op := NewOwnerInvitation(repo, invitationStorage{}, locks, accounts)
	if _, err := op.Invite(context.Background(), 7, "Ada", "ada@example.test"); errs.KindOf(err) != errs.Unsupported || accounts.invited || locks.held {
		t.Fatalf("unsupported invitation: %v", err)
	}
	accounts.err = nil
	repo.tenant.Status = domain.StatusSuspended
	if _, err := op.Invite(context.Background(), 7, "Ada", "ada@example.test"); !errors.Is(err, domain.ErrForbidden) || accounts.invited || locks.held {
		t.Fatalf("suspended tenant invitation: %v", err)
	}
}
