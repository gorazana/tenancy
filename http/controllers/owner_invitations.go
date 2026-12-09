package controllers

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	contractshttp "github.com/goravel/framework/contracts/http"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/http/requests"
	"github.com/gorazana/tenancy/usecases"
)

// The people tab's owner actions (ADR-23 R62.4): invite the owner, issue a
// new invitation link, withdraw the invitation, send a reset link and
// cancel it. Each needs tenancy.owners.manage and tenancy.tenants.view, and
// a person: a link is shown once to the operator who asked for it, through
// one corehttp.FlashSecret value (ADR-23 R62.1), and never put in old
// input, notices, logs or audit records.

// ownerLinkFlash is the one-time session value holding a link for the
// operator's next tenant page.
const ownerLinkFlash = "tenancy_owner_link"

// revealedLink is the flashed link with the tenant it belongs to.
type revealedLink struct {
	Tenant uint `json:"tenant"`
	props.LinkReveal
}

// ownerActor checks the landlord host, the signed-in person and both
// permissions of the people tab's owner actions.
func (c *LandlordController) ownerActor(ctx contractshttp.Context) (uint, contractshttp.Response) {
	id, denied := c.actor(ctx, "tenancy.owners.manage")
	if denied != nil {
		return 0, denied
	}
	if !facades.Gate(ctx).Allows("tenancy.tenants.view", nil) || !person(ctx) {
		return 0, corehttp.ForbiddenResponse(ctx)
	}
	return id, nil
}

// person reports an actor that may receive a link: a User or a Support
// session, never a Service credential (ADR-23 R62.1).
func person(ctx contractshttp.Context) bool {
	kind := kernelscope.From(ctx).Actor.Kind
	return kind == kernelscope.User || kind == kernelscope.Support
}

// InviteTenantOwner invites the tenant's owner through security.accounts
// (ADR-23 R43, R62.4) and shows the invitation link once.
func (c *LandlordController) InviteTenantOwner(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.ownerActor(ctx); denied != nil {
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
	link, err := c.admin.Owners().Invite(ctx, id, input.Name, input.Email)
	if link.URL != "" {
		// The invitation exists: its link is shown even when the catalogue
		// sync after it failed.
		revealLink(ctx, id, link, input.Name, input.Email)
	}
	if err != nil && link.URL != "" {
		return permissionsWarning(ctx, err, back)
	}
	if err != nil {
		return ownerInvitationFailure(ctx, err, back, old)
	}
	return linkIssued(ctx, link, input.Email, back, map[string]any{"owner_invitation": ownerInvitationJSON(ctx, usecases.OwnerOutcome{Status: linkStatus(link), Link: &link}, input.Email)})
}

// RenewTenantOwnerInvitation issues a new invitation link for a pending
// owner invitation; every earlier link stops working.
func (c *LandlordController) RenewTenantOwnerInvitation(ctx contractshttp.Context) contractshttp.Response {
	return c.ownerLinkAction(ctx, func(id uint, account kernelscope.ActorID) (usecases.IssuedLink, error) {
		return c.admin.Owners().Renew(ctx, id, account)
	})
}

// WithdrawTenantOwnerInvitation withdraws a pending owner invitation.
func (c *LandlordController) WithdrawTenantOwnerInvitation(ctx contractshttp.Context) contractshttp.Response {
	return c.ownerLinkAction(ctx, func(id uint, account kernelscope.ActorID) (usecases.IssuedLink, error) {
		return usecases.IssuedLink{}, c.admin.Owners().Withdraw(ctx, id, account)
	})
}

// CancelTenantOwnerReset withdraws an owner's pending reset link.
func (c *LandlordController) CancelTenantOwnerReset(ctx contractshttp.Context) contractshttp.Response {
	return c.ownerLinkAction(ctx, func(id uint, account kernelscope.ActorID) (usecases.IssuedLink, error) {
		return usecases.IssuedLink{}, c.admin.Owners().CancelReset(ctx, id, account)
	})
}

// SendTenantOwnerReset issues a password reset link to an active owner of
// the tenant, shown once to the operator and emailed when mail works.
func (c *LandlordController) SendTenantOwnerReset(ctx contractshttp.Context) contractshttp.Response {
	if _, denied := c.ownerActor(ctx); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "people")
	email := strings.ToLower(strings.TrimSpace(ctx.Request().Input("reset_email")))
	old := map[string]any{"reset_email": email}
	link, err := c.admin.Owners().SendReset(ctx, id, email)
	if errs.Is(err, "tenancy.owner.not_owner") {
		return corehttp.FailedResponse(ctx, 422, tr(ctx, "not_an_active_owner"), corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace, Old: old, Errors: map[string]string{"reset_email": tr(ctx, "not_an_active_owner")}})
	}
	if err != nil {
		return ownerInvitationFailure(ctx, err, back, old)
	}
	revealLink(ctx, id, link.Link, link.Name, link.Email)
	return linkIssued(ctx, link.Link, link.Email, back, map[string]any{"link": linkJSON(link.Link, link.Email)})
}

// ownerLinkAction runs one link action on the account named in the form.
// An issued link is shown once; a revocation reports done.
func (c *LandlordController) ownerLinkAction(ctx contractshttp.Context, action func(uint, kernelscope.ActorID) (usecases.IssuedLink, error)) contractshttp.Response {
	if _, denied := c.ownerActor(ctx); denied != nil {
		return denied
	}
	id, err := requests.ID(ctx)
	if err != nil {
		return corehttp.NotFoundResponse(ctx)
	}
	back := tabPath(id, "people")
	account, err := strconv.ParseUint(strings.TrimSpace(ctx.Request().Input("account")), 10, 64)
	if err != nil || account == 0 {
		return corehttp.ValidationResponse(ctx, corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace})
	}
	link, err := action(id, kernelscope.ActorID(account))
	if err != nil {
		return ownerInvitationFailure(ctx, err, back, nil)
	}
	if link.URL == "" {
		return landlordDone(ctx, tr(ctx, "owner_link_withdrawn"), back)
	}
	revealLink(ctx, id, link.Link, link.Name, link.Email)
	return linkIssued(ctx, link.Link, link.Email, back, map[string]any{"link": linkJSON(link.Link, link.Email)})
}

// linkStatus is the OwnerOutcome status of an issued invitation.
func linkStatus(link security.Link) string {
	if link.Mailed {
		return usecases.OwnerMailed
	}
	return usecases.OwnerLink
}

// linkIssued answers an issued link: a notice that says whether it was
// emailed, and for JSON clients the link in this response body only.
func linkIssued(ctx contractshttp.Context, link security.Link, email, back string, body map[string]any) contractshttp.Response {
	message, tone := tr(ctx, "link_emailed", map[string]any{"email": email}), corehttp.ToneSuccess
	if !link.Mailed {
		message, tone = tr(ctx, "link_not_emailed"), corehttp.ToneWarning
	}
	corehttp.FlashNotice(ctx, tone, message)
	body["message"] = message
	return corehttp.SuccessResponse(ctx, body, corehttp.ResponseOptions{Redirect: back})
}

// revealLink keeps the link for the operator's next tenant page. JSON
// clients get it in the response body instead.
func revealLink(ctx contractshttp.Context, tenant uint, link security.Link, name, email string) {
	if corehttp.WantsJSON(ctx) || link.URL == "" {
		return
	}
	encoded, err := json.Marshal(revealedLink{Tenant: tenant, LinkReveal: props.LinkReveal{Name: name, Email: email, Purpose: string(link.Purpose), URL: link.URL, ExpiresAt: stamp(link.Expires), Mailed: link.Mailed}})
	if err == nil {
		corehttp.FlashSecret(ctx, ownerLinkFlash, string(encoded))
	}
}

// pullLink consumes the one-time link for this tenant's page, in the
// installation realm only.
func pullLink(ctx contractshttp.Context, tenant uint) *props.LinkReveal {
	if corehttp.WantsJSON(ctx) || kernelscope.From(ctx).Tenant != 0 {
		return nil
	}
	encoded := corehttp.PullSecret(ctx, ownerLinkFlash)
	if encoded == "" {
		return nil
	}
	var value revealedLink
	if json.Unmarshal([]byte(encoded), &value) != nil || value.Tenant != tenant || value.URL == "" {
		return nil
	}
	return &value.LinkReveal
}

// linkJSON is an issued link for a JSON client: in this response only.
func linkJSON(link security.Link, email string) map[string]any {
	return map[string]any{"purpose": string(link.Purpose), "email": email, "expires_at": stamp(link.Expires), "mailed": link.Mailed, "link": link.URL}
}

// ownerInvitationJSON reports the owner invitation of a creation (ADR-23
// R62.3). Only a person receives the link; a Service credential gets the
// status without it (R62.1).
func ownerInvitationJSON(ctx contractshttp.Context, outcome usecases.OwnerOutcome, email string) props.APIOwnerInvitation {
	return ownerInvitation(outcome, email, person(ctx))
}

// ownerInvitation is ownerInvitationJSON for an actor that is, or is not,
// a person.
func ownerInvitation(outcome usecases.OwnerOutcome, email string, person bool) props.APIOwnerInvitation {
	result := props.APIOwnerInvitation{Status: outcome.Status, Email: email, Reason: outcome.Reason}
	if outcome.Link != nil {
		result.ExpiresAt = stamp(outcome.Link.Expires)
		if person {
			result.Link = outcome.Link.URL
		}
	}
	return result
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ownerInvitationFailure answers the identity provider's refusals by kind:
// it cannot invite (Unsupported), the email is already in the tenant
// (Conflict, the account unchanged), the address is not an active owner or
// the input is invalid (Invalid), too many links were issued (RateLimited).
func ownerInvitationFailure(ctx contractshttp.Context, err error, back string, old map[string]any) contractshttp.Response {
	options := corehttp.ResponseOptions{Redirect: back, Namespace: landlordNamespace, Old: old}
	switch {
	case errs.Is(err, "tenancy.owner.not_owner"):
		options.Errors = map[string]string{"owner_email": tr(ctx, "not_an_active_owner")}
		return corehttp.FailedResponse(ctx, 422, tr(ctx, "not_an_active_owner"), options)
	case errs.KindOf(err) == errs.Unsupported:
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_invitation_unavailable"), options)
	case errs.KindOf(err) == errs.Conflict:
		return corehttp.FailedResponse(ctx, 409, tr(ctx, "owner_email_taken"), options)
	case errs.KindOf(err) == errs.Invalid:
		return corehttp.FailedResponse(ctx, 422, tr(ctx, "review_the_tenant_owner_name_email"), options)
	case errs.KindOf(err) == errs.RateLimited:
		return corehttp.FailedResponse(ctx, 429, tr(ctx, "owner_link_rate_limited"), options)
	case errs.KindOf(err) == errs.NotFound:
		return corehttp.NotFoundResponse(ctx, options)
	}
	return landlordFailure(ctx, err, back, old)
}

// ownerCreated reports the owner invitation of a tenant just created
// (ADR-23 R62.3): the link once, and whether it was emailed or why no
// invitation was sent. The operator lands on the people tab.
func ownerCreated(ctx contractshttp.Context, id uint, outcome usecases.OwnerOutcome, name, email string) {
	switch outcome.Status {
	case usecases.OwnerMailed, usecases.OwnerLink:
		revealLink(ctx, id, *outcome.Link, name, email)
	case usecases.OwnerNotSent:
		// The error code only: never the provider's text.
		corehttp.Log(ctx).Warningf("Tenant %d owner was not invited: %s", id, outcome.Reason)
	}
}

// ownerCreatedMessage is the notice for a creation's owner outcome.
func ownerCreatedMessage(ctx contractshttp.Context, outcome usecases.OwnerOutcome, email string) (string, string) {
	switch outcome.Status {
	case usecases.OwnerMailed:
		return tr(ctx, "invitation_emailed", map[string]any{"email": email}), corehttp.ToneSuccess
	case usecases.OwnerLink:
		return tr(ctx, "invitation_not_emailed"), corehttp.ToneWarning
	case usecases.OwnerNotSent:
		if outcome.Unsupported {
			return tr(ctx, "invitation_not_sent_unsupported"), corehttp.ToneWarning
		}
		return tr(ctx, "invitation_not_sent", map[string]any{"reason": outcome.Reason}), corehttp.ToneWarning
	}
	return "", ""
}
