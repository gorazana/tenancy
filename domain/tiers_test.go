package domain

import (
	"strings"
	"testing"
)

func TestTierCodeFromName(t *testing.T) {
	for _, test := range []struct {
		name string
		used []string
		want string
	}{
		{"  Équipe Premium  ", nil, "equipe-premium"},
		{"Standard", []string{"standard", "standard-2", "standard-4"}, "standard-3"},
		{"企業", nil, "tier"},
		{"企業", []string{"tier"}, "tier-2"},
		{strings.Repeat("a", 200), []string{strings.Repeat("a", 63)}, strings.Repeat("a", 61) + "-2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := TierCodeFromName(test.name, test.used); got != test.want {
				t.Fatalf("code = %q, want %q", got, test.want)
			}
		})
	}
}
