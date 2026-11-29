package controllers

import "testing"

// The host logo is cached only at the URL that names its current version.
func TestHostLogoCacheControlNeedsTheCurrentVersion(t *testing.T) {
	cases := map[[2]string]string{
		{"1700000000", "1700000000"}: "public, max-age=86400",
		{"1600000000", "1700000000"}: "no-cache",
		{"", "1700000000"}:           "no-cache",
		{"", ""}:                     "no-cache",
	}
	for in, want := range cases {
		if got := hostLogoCacheControl(in[0], in[1]); got != want {
			t.Fatalf("hostLogoCacheControl(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}
