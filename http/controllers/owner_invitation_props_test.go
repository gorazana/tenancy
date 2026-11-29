package controllers

import (
	"github.com/gorazana/tenancy/http/props"
	"testing"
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
		page := recordPage(recordInput{Tab: tc.tab, Can: props.TenantAbilities{ProvisionOwner: tc.grant}, OwnerReady: tc.ready, OwnerInvitationReady: tc.mail})
		if page.OwnerInvitationReady != tc.want {
			t.Fatalf("%#v: invitation ready = %v", tc, page.OwnerInvitationReady)
		}
	}
}
