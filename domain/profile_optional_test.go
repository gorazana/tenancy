package domain

import (
	"strings"
	"testing"
)

func TestProfileFieldsAreAllOptional(t *testing.T) {
	profile, fields := (Profile{}).Normalize()
	if len(fields) != 0 || !profile.Empty() {
		t.Fatalf("empty optional profile rejected: %#v, %#v", profile, fields)
	}
}

func TestInvalidProfileWebsiteSuggestsNeutralExample(t *testing.T) {
	_, fields := (Profile{Website: "https://"}).Normalize()
	hint := fields["website"]
	if hint == "" || strings.Contains(strings.ToLower(hint), "tenant") || !strings.Contains(hint, "https://portal.example.org") {
		t.Fatalf("invalid website needs a usable, neutral example: %q", hint)
	}
}
