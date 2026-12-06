package controllers

import (
	"errors"
	"strconv"

	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
)

// InviteTenantOwner invites the tenant's owner through security.accounts
// (ADR-23 R43). The identity provider sends its own invitation; no password
// is chosen, shown or sent here. Owner recovery is the provider's own
// password reset.
func (c *LandlordController) InviteTenantOwner(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "people")
	input, err := requests.ParseTenantOwner(ctx)
	if err != nil {
		return landlordFailure(ctx, err, back, nil)
	}
	old := map[string]any{"owner_name": input.Name, "owner_email": input.Email}
	if c.ownerInviter == nil {
		return ownerInvitationFailure(ctx, errs.New(errs.Unsupported, "tenancy.owner.invitations_unsupported", "tenancy.owner_invitation_unavailable"), back, old)
	}
	_, err = c.ownerInviter.Invite(ctx, id, input.Name, input.Email)
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		return permissionsWarning(ctx, err, back)
	}
	if err != nil {
		return ownerInvitationFailure(ctx, err, back, old)
	}
	corehttp.Audit(ctx, corecontracts.AuditEvent{Type: "tenancy.owner.invitation_requested", Module: "tenancy", Action: "owner.invitation_requested", Outcome: corecontracts.AuditSuccess, SubjectKind: "tenant", SubjectID: strconv.FormatUint(uint64(id), 10)})
	return landlordDone(ctx, tr(ctx, "owner_invitation_requested"), back)
}

// ownerInvitationFailure answers the identity provider's refusals by kind:
// it cannot invite (Unsupported), the email is already in the tenant
// (Conflict, the account unchanged), or the name or email is invalid.
func ownerInvitationFailure(ctx contractshttp.Context, err error, back string, old map[string]any) contractshttp.Response {
	options := corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace, Old: old}
	switch errs.KindOf(err) {
	case errs.Unsupported:
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_invitation_unavailable"), options)
	case errs.Conflict:
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_email_taken"), options)
	case errs.Invalid:
		return corehttp.FailedResponse(ctx, 422, tr(ctx, "review_the_tenant_owner_name_email"), options)
	}
	return landlordFailure(ctx, err, back, old)
}

// ownerNotInvited reports a tenant created without its owner invitation
// (ADR-23 R43): the tenant stays and the people tab invites again.
func ownerNotInvited(ctx contractshttp.Context, err error, id uint) contractshttp.Response {
	corehttp.Log(ctx).Warningf("Tenant %d owner was not invited: %v", id, err)
	message := tr(ctx, "owner_not_invited")
	corehttp.FlashNotice(ctx, corehttp.ToneWarning, message)
	return corehttp.SuccessResponse(ctx, map[string]any{"message": message, "owner_invited": false}, corehttp.ResponseOptions{Redirect: tabPath(id, "people")})
}
