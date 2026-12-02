package contracts_test

import (
	"context"
	"testing"

	"github.com/gorazana/core/authz/permissionset"
	"github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/requestmemo"
	"github.com/gorazana/tenancy/contracts"
)

func TestStoreSelectionIsolatesMemoAndPermissionsForSameTenant(t *testing.T) {
	parent := permissionset.With(requestmemo.With(scope.WithTenant(t.Context(), 7)))
	first := contracts.WithStore(parent, "shared")
	load := func(value string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return value, nil }
	}
	key := requestmemo.KeyFor(first, "tenancy.profile", 19, "")
	if got, err := requestmemo.Load(first, key, load("original")); err != nil || got != "original" {
		t.Fatalf("original store profile = %q, %v", got, err)
	}
	allow := func(context.Context, uint) ([]string, error) { return []string{"tenancy.profile.edit"}, nil }
	deny := func(context.Context, uint) ([]string, error) { return nil, nil }
	if ok, err := permissionset.From(first).Allows(first, 19, "tenancy.profile.edit", allow); err != nil || !ok {
		t.Fatalf("original store permission = %v, %v", ok, err)
	}

	second := contracts.WithStore(first, "isolated")
	if got, err := requestmemo.Load(second, requestmemo.KeyFor(second, "tenancy.profile", 19, ""), load("restored")); err != nil || got != "restored" {
		t.Errorf("another physical store reused the original profile: %q, %v", got, err)
	}
	if ok, err := permissionset.From(second).Allows(second, 19, "tenancy.profile.edit", deny); err != nil || ok {
		t.Errorf("another physical store reused the original grant: %v, %v", ok, err)
	}
	if got, err := requestmemo.Load(first, key, load("unexpected reload")); err != nil || got != "original" {
		t.Errorf("selecting another store changed its parent's memo: %q, %v", got, err)
	}
	if ok, _ := permissionset.From(first).Peek(first, 19, "tenancy.profile.edit"); !ok {
		t.Error("selecting another store invalidated its parent's permission set")
	}
}

func TestStoreSelectionPreservesScopeAndCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	want := scope.Scope{Tenant: 7, Actor: scope.Actor{ID: 19, Kind: scope.User}, Correlation: "request-123", Locale: "fr", TimeZone: "UTC"}
	selected := contracts.WithStore(scope.With(parent, want), "isolated")
	if got := scope.From(selected); got != want {
		t.Fatalf("physical store selection changed authority: %#v", got)
	}
	if connection, ok := contracts.Store(selected); !ok || connection != "isolated" {
		t.Fatalf("physical store = %q, %v", connection, ok)
	}
	if _, ok := contracts.Store(parent); ok {
		t.Fatal("physical store selection changed its parent")
	}
	cancel()
	if selected.Err() != context.Canceled {
		t.Fatal("physical store selection lost cancellation")
	}
}
