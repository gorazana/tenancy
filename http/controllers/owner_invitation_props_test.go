package controllers

import (
	"testing"
	"time"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/tenancy/http/props"
	"github.com/gorazana/tenancy/usecases"
)

func TestOwnerInvitationPropsRequireTheAuthorizedReadyPeopleTab(t *testing.T) {
	for _, tc := range []struct {
		tab                      string
		grant, ready, mail, want bool
	}{
		{"people", true, true, true, true},
		{"people", false, true, true, false},
		{"people", true, false, true, false},
		{"people", true, true, false, false},
		{"overview", true, true, true, false},
	} {
		page := recordPage(recordInput{Tab: tc.tab, Can: props.TenantAbilities{ManageOwners: tc.grant}, OwnerReady: tc.ready, OwnerInvitationReady: tc.mail})
		if page.OwnerInvitationReady != tc.want {
			t.Fatalf("%#v: invitation ready = %v", tc, page.OwnerInvitationReady)
		}
	}
}

// ADR-23 R62.4: pending owner links reach the people tab only, without
// their links; a link just issued is shown once on any tab.
func TestPendingOwnersReachOnlyThePeopleTab(t *testing.T) {
	owners := &props.TenantOwners{Invitations: []props.PendingOwnerLink{{Account: 42, Name: "Ada", Email: "ada@example.test"}}, Resets: []props.PendingOwnerLink{}}
	reveal := &props.LinkReveal{Email: "ada@example.test", Purpose: "invitation", URL: "https://org.example.test/invitation/secret"}
	in := recordInput{Tab: "people", Can: props.TenantAbilities{ManageOwners: true}, OwnerReady: true, OwnerInvitationReady: true, Owners: owners, LinkReveal: reveal}
	if page := recordPage(in); page.Owners != owners || page.LinkReveal != reveal {
		t.Fatalf("people tab = %+v %+v", page.Owners, page.LinkReveal)
	}
	in.Tab = "overview"
	if page := recordPage(in); page.Owners != nil || page.LinkReveal != reveal {
		t.Fatalf("overview = %+v %+v", page.Owners, page.LinkReveal)
	}
	in.Tab, in.Can.ManageOwners = "people", false
	if page := recordPage(in); page.Owners != nil {
		t.Fatalf("people tab without tenancy.owners.manage = %+v", page.Owners)
	}
}

// ADR-23 R62.1, R62.3: the API returns the owner's link to a person only.
func TestOwnerInvitationLinkGoesToPeopleOnly(t *testing.T) {
	link := security.Link{Account: 42, Purpose: security.LinkInvitation, URL: "https://org.example.test/invitation/secret", Expires: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	outcome := usecases.OwnerOutcome{Status: usecases.OwnerLink, Link: &link}
	if got := ownerInvitation(outcome, "ada@example.test", true); got != (props.APIOwnerInvitation{Status: "link", Email: "ada@example.test", ExpiresAt: "2026-12-15T09:00:00Z", Link: link.URL}) {
		t.Fatalf("person = %+v", got)
	}
	if got := ownerInvitation(outcome, "ada@example.test", false); got.Link != "" || got.Status != "link" || got.ExpiresAt == "" {
		t.Fatalf("service = %+v", got)
	}
	if got := ownerInvitation(usecases.OwnerOutcome{Status: usecases.OwnerNotSent, Reason: "tenancy.accounts.unbound"}, "ada@example.test", true); got != (props.APIOwnerInvitation{Status: "not_sent", Email: "ada@example.test", Reason: "tenancy.accounts.unbound"}) {
		t.Fatalf("not sent = %+v", got)
	}
}
