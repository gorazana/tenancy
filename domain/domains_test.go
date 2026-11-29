package domain

import (
	"errors"
	"testing"
)

func TestCanonicalHostPrefersPrimaryAndFallsBackToLexicalOrder(t *testing.T) {
	flagged := []Domain{{Host: "alpha.example.test"}, {Host: "zeta.example.test", Primary: true}}
	if host, ok := CanonicalHost(flagged); !ok || host != "zeta.example.test" {
		t.Fatalf("primary host = %q %v", host, ok)
	}
	legacy := []Domain{{Host: "zeta.example.test"}, {Host: "Alpha.Example.Test"}, {Host: "bad host"}}
	if host, ok := CanonicalHost(legacy); !ok || host != "alpha.example.test" {
		t.Fatalf("fallback host = %q %v", host, ok)
	}
	if _, ok := CanonicalHost([]Domain{{Host: "bad host"}}); ok {
		t.Fatal("an unusable domain produced a canonical host")
	}
	if _, ok := CanonicalHost(nil); ok {
		t.Fatal("a tenant without domains produced a canonical host")
	}
}

func TestRemovingThePrimaryDomainNeedsAnotherPrimaryFirst(t *testing.T) {
	domains := []Domain{{Host: "a.example.test", Primary: true}, {Host: "b.example.test"}}
	if err := CheckRemoveDomain(domains, "a.example.test"); !errors.Is(err, ErrPrimaryDomain) || !errors.Is(err, ErrConflict) {
		t.Fatalf("primary removal = %v", err)
	}
	if err := CheckRemoveDomain(domains, "b.example.test"); err != nil {
		t.Fatalf("secondary removal = %v", err)
	}
	if err := CheckRemoveDomain(domains[:1], "a.example.test"); err != nil {
		t.Fatalf("last domain removal = %v", err)
	}
	if err := CheckRemoveDomain(domains, "c.example.test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown removal = %v", err)
	}
}

func TestMakePrimaryAcceptsOnlyOwnedHosts(t *testing.T) {
	domains := []Domain{{Host: "a.example.test", Primary: true}, {Host: "b.example.test"}}
	if err := CheckMakePrimary(domains, "b.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := CheckMakePrimary(domains, "other.example.test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign host = %v", err)
	}
	if PrimaryHost(domains) != "a.example.test" || PrimaryHost(domains[1:]) != "" {
		t.Fatal("primary host lookup")
	}
}
