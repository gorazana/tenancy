package controllers

import (
	"context"
	"errors"
	"strconv"

	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
)

type ownerInvitations interface {
	InvitationsAvailable(context.Context) bool
	Invite(context.Context, uint, corecontracts.TenantOwnerInput) (uint, error)
}

func ownerInvitationReady(ctx context.Context, owner OwnerProvisioner) bool {
	invites, ok := owner.(ownerInvitations)
	return ok && invites.InvitationsAvailable(ctx)
}

func (c *LandlordController) InviteTenantOwner(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.actor(ctx, "tenancy.tenants.update"); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "people")
	invites, ok := c.ownerProvisioner.(ownerInvitations)
	if !ok || !invites.InvitationsAvailable(ctx) {
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_invitation_unavailable"), corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace})
	}
	input := corecontracts.TenantOwnerInput{}
	owner, found, err := c.ownerProvisioner.Owner(ctx, id)
	if err == nil && !found {
		input, err = requests.ParseTenantOwner(ctx)
	}
	if err != nil {
		return landlordFailure(ctx, err, back, map[string]any{"owner_name": input.Name, "owner_email": input.Email})
	}
	if found {
		input.Name, input.Email = owner.Name, owner.Email
	}
	_, err = invites.Invite(ctx, id, input)
	if errors.Is(err, corecontracts.ErrTenantOwnerInvitationLimited) {
		return corehttp.FailedResponse(ctx, 429, tr(ctx, "owner_invitation_limited"), corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace})
	}
	if errors.Is(err, corecontracts.ErrMailDeliveryUnavailable) {
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_invitation_unavailable"), corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace})
	}
	if errors.Is(err, corecontracts.ErrTenantUnavailable) {
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_invitation_domain_required"), corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace})
	}
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		return permissionsWarning(ctx, err, back)
	}
	if err != nil {
		return landlordFailure(ctx, err, back, map[string]any{"owner_name": input.Name, "owner_email": input.Email})
	}
	corehttp.Audit(ctx, corecontracts.AuditEvent{Type: "tenancy.owner.invitation_requested", Module: "tenancy", Action: "owner.invitation_requested", Outcome: corecontracts.AuditSuccess, SubjectKind: "tenant", SubjectID: strconv.FormatUint(uint64(id), 10)})
	return landlordDone(ctx, tr(ctx, "owner_invitation_requested"), back)
}
