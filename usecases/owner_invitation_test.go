package usecases

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gorazana/core/contracts/security"
	securityfake "github.com/gorazana/core/contracts/security/fake"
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

func (a *invitationAccounts) Invite(ctx context.Context, in security.Invitation) (security.Link, error) {
	if !a.lock.held {
		return security.Link{}, errors.New("tenant lock was released before inviting")
	}
	if a.err != nil {
		return security.Link{}, a.err
	}
	a.scope = kernelscope.From(ctx)
	a.store, _ = contracts.Store(ctx)
	a.input = in
	a.invited = true
	return security.Link{Account: 42, Purpose: security.LinkInvitation, URL: "https://org.example.test/invitation/secret"}, nil
}

func TestOwnerInvitationUsesLockedTenantScopeAsOwner(t *testing.T) {
	locks := &invitationLock{}
	accounts := &invitationAccounts{lock: locks}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "isolated"}}
	op := NewOwnerInvitation(repo, invitationStorage{}, locks, accounts)
	link, err := op.Invite(context.Background(), 7, "Ada", "ada@example.test")
	want := security.Invitation{Name: "Ada", Email: "ada@example.test", Owner: true}
	if err != nil || link.Account != 42 || link.URL == "" || !accounts.invited || uint(accounts.scope.Tenant) != 7 || accounts.store != "isolated" || accounts.input.Name != want.Name || accounts.input.Email != want.Email || !accounts.input.Owner || len(accounts.input.Grant) != 0 || locks.held {
		t.Fatalf("invitation: %+v, %v, %#v, lock=%v", link, err, accounts, locks.held)
	}
}

func TestOwnerInvitationRejectsUnsupportedProvidersAndTenants(t *testing.T) {
	locks := &invitationLock{}
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "shared"}}
	if _, err := NewOwnerInvitation(repo, invitationStorage{}, locks, nil).Invite(context.Background(), 7, "Ada", "ada@example.test"); errs.KindOf(err) != errs.Unsupported || !errs.Is(err, "tenancy.accounts.unbound") || locks.held {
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
	for name, tenant := range map[string]domain.Tenant{
		"archived":      {ID: 7, Status: domain.StatusArchived, Connection: "shared"},
		"platform site": {ID: 7, Status: domain.StatusActive, Connection: "shared", Purpose: domain.PurposePlatformSite},
	} {
		repo.tenant = tenant
		if _, err := op.Invite(context.Background(), 7, "Ada", "ada@example.test"); err == nil || accounts.invited {
			t.Fatalf("%s tenant invitation: %v", name, err)
		}
		if _, err := NewOwnerInvitation(repo, invitationStorage{}, anyLocks{}, accounts).Pending(context.Background(), 7); err == nil {
			t.Fatalf("%s tenant pending links: %v", name, err)
		}
	}
}

// anyLocks grants every lock.
type anyLocks struct{}

func (anyLocks) Acquire(ctx context.Context, _ string, _ bool) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func peopleFixture(t *testing.T) (*OwnerInvitation, *securityfake.Store, *recordingWriter) {
	t.Helper()
	store := securityfake.NewStore()
	repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Status: domain.StatusActive, Connection: "shared"}}
	owners := NewOwnerInvitation(repo, invitationStorage{}, anyLocks{}, securityfake.NewAccounts(store))
	writer := &recordingWriter{}
	owners.Recorder = Recorder{Writer: writer}
	return owners, store, writer
}

// secretOf is a link's last path segment: the part no record may hold.
func secretOf(link security.Link) string { return link.URL[strings.LastIndex(link.URL, "/")+1:] }

// ADR-23 R62.4: the people tab lists pending owner invitations without any
// link, renews and withdraws them; every action is audited without secret.
func TestOwnersPendingRenewAndWithdraw(t *testing.T) {
	owners, store, writer := peopleFixture(t)
	ctx := context.Background()
	first, err := owners.Invite(ctx, 7, "Ada Owner", "ada@example.test")
	if err != nil || first.URL == "" {
		t.Fatalf("Invite = %+v, %v", first, err)
	}
	// A member invitation is not the operator's to see.
	if _, err := securityfake.NewAccounts(store).Invite(kernelscope.WithTenant(ctx, 7), security.Invitation{Name: "Member", Email: "member@example.test"}); err != nil {
		t.Fatal(err)
	}
	pending, err := owners.Pending(ctx, 7)
	if err != nil || len(pending.Invitations) != 1 || pending.Invitations[0].Account != first.Account || len(pending.Resets) != 0 {
		t.Fatalf("Pending = %+v, %v", pending, err)
	}
	if strings.Contains(fmt.Sprintf("%+v", pending), secretOf(first)) {
		t.Fatal("the pending list carries the link's secret")
	}
	renewed, err := owners.Renew(ctx, 7, first.Account)
	if err != nil || renewed.URL == "" || renewed.URL == first.URL {
		t.Fatalf("Renew = %+v, %v", renewed, err)
	}
	if err := store.Redeem(7, first.URL, "chosen"); err == nil {
		t.Fatal("the replaced link still works")
	}
	if err := owners.Withdraw(ctx, 7, first.Account); err != nil {
		t.Fatalf("Withdraw = %v", err)
	}
	if err := store.Redeem(7, renewed.URL, "chosen"); err == nil {
		t.Fatal("a withdrawn invitation still works")
	}
	if pending, _ := owners.Pending(ctx, 7); len(pending.Invitations) != 0 {
		t.Fatalf("Pending after withdraw = %+v", pending)
	}
	types := []string{}
	for _, event := range writer.events {
		types = append(types, event.Type)
		record := fmt.Sprintf("%+v", event)
		for _, secret := range []string{secretOf(first), secretOf(renewed.Link)} {
			if strings.Contains(record, secret) {
				t.Fatalf("audit event carries a link: %s", record)
			}
		}
	}
	if strings.Join(types, ",") != "tenancy.owner.invited,tenancy.owner.link_issued,tenancy.owner.link_revoked" {
		t.Fatalf("audit = %v", types)
	}
}

// ADR-23 R62.4: a reset link goes to an active owner only; any other
// address is errs.Invalid. A pending reset link is listed and cancelled.
func TestOwnersSendAndCancelResetLinks(t *testing.T) {
	owners, store, writer := peopleFixture(t)
	ctx := context.Background()
	invited, err := owners.Invite(ctx, 7, "Ada Owner", "ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owners.SendReset(ctx, 7, "ada@example.test"); errs.KindOf(err) != errs.Invalid {
		t.Fatalf("reset link for an invited owner = %v; want Invalid", err)
	}
	if err := store.Redeem(7, invited.URL, "chosen"); err != nil {
		t.Fatal(err)
	}
	store.Account(7, "Member", "member@example.test")
	for _, email := range []string{"member@example.test", "nobody@example.test"} {
		if _, err := owners.SendReset(ctx, 7, email); errs.KindOf(err) != errs.Invalid || !errs.Is(err, "tenancy.owner.not_owner") {
			t.Fatalf("reset link for %s = %v; want not an active owner", email, err)
		}
	}
	link, err := owners.SendReset(ctx, 7, "ada@example.test")
	if err != nil || link.Purpose != security.LinkReset || link.URL == "" {
		t.Fatalf("SendReset = %+v, %v", link, err)
	}
	pending, err := owners.Pending(ctx, 7)
	if err != nil || len(pending.Resets) != 1 || pending.Resets[0].Account != invited.Account || len(pending.Invitations) != 0 {
		t.Fatalf("Pending = %+v, %v", pending, err)
	}
	if _, err := owners.Renew(ctx, 7, invited.Account); errs.KindOf(err) != errs.Invalid {
		t.Fatalf("invitation link for an active owner = %v; want Invalid", err)
	}
	if err := owners.CancelReset(ctx, 7, invited.Account); err != nil {
		t.Fatalf("CancelReset = %v", err)
	}
	if err := store.Redeem(7, link.URL, "chosen"); err == nil {
		t.Fatal("a cancelled reset link still works")
	}
	for _, event := range writer.events {
		if strings.Contains(fmt.Sprintf("%+v", event), secretOf(link.Link)) || strings.Contains(fmt.Sprintf("%+v", event), "/reset-password/") {
			t.Fatalf("audit event carries a link: %+v", event)
		}
	}
	last := writer.events[len(writer.events)-1]
	if last.Type != "tenancy.owner.link_revoked" || last.Metadata["purpose"] != "reset" || last.SubjectID != "7" {
		t.Fatalf("last audit = %+v", last)
	}
}
