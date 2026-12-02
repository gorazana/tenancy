package usecases

import (
	"context"
	"errors"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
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

func (invitationStorage) Migrate(context.Context, string) error { return nil }

type invitationAccounts struct {
	corecontracts.TenantAccounts
	ready, invited bool
	lock           *invitationLock
	scope          kernelscope.Scope
	store          string
	input          corecontracts.TenantOwnerInput
}

func (a *invitationAccounts) InvitationsAvailable(context.Context) bool { return a.ready }
func (a *invitationAccounts) InviteOwner(ctx context.Context, in corecontracts.TenantOwnerInput) (uint, error) {
	if !a.lock.held {
		return 0, errors.New("tenant lock was released before inviting")
	}
	a.scope = kernelscope.From(ctx)
	a.store, _ = contracts.Store(ctx)
	a.input = in
	a.invited = true
	return 42, nil
}

func TestOwnerInvitationUsesLockedTenantScopeAndNeverForwardsAPassword(t *testing.T) {
	locks := &invitationLock{}
	accounts := &invitationAccounts{ready: true, lock: locks}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "isolated"}}
	op := NewProvisionOwner(repo, invitationStorage{}, locks, accounts)
	id, err := op.Invite(context.Background(), 7, corecontracts.TenantOwnerInput{Name: "Ada", Email: "ada@example.test", Password: "must-not-be-forwarded"})
	if err != nil || id != 42 || !accounts.invited || uint(accounts.scope.Tenant) != 7 || accounts.store != "isolated" || accounts.input.Password != "" || locks.held {
		t.Fatalf("invitation: %d, %v, %#v, lock=%v", id, err, accounts, locks.held)
	}
}

func TestOwnerInvitationRejectsUnavailableMailAndTenants(t *testing.T) {
	locks := &invitationLock{}
	accounts := &invitationAccounts{lock: locks}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "shared"}}
	op := NewProvisionOwner(repo, invitationStorage{}, locks, accounts)
	if _, err := op.Invite(context.Background(), 7, corecontracts.TenantOwnerInput{}); !errors.Is(err, corecontracts.ErrMailDeliveryUnavailable) || accounts.invited || locks.held {
		t.Fatalf("unconfigured invitation: %v", err)
	}
	accounts.ready = true
	repo.tenant.Status = domain.StatusSuspended
	if _, err := op.Invite(context.Background(), 7, corecontracts.TenantOwnerInput{}); !errors.Is(err, domain.ErrForbidden) || accounts.invited || locks.held {
		t.Fatalf("suspended tenant invitation: %v", err)
	}
}
