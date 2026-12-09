package readsources

import (
	"context"
	"errors"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/kernel/subject"
)

// ADR-23 R59.8.4: the read source authorises the actor already in scope, on
// the unchanged ctx, and never asks for another one.
func TestAuthorizeUsesOnlyTheActorInScope(t *testing.T) {
	user := func(id kernelscope.ActorID) kernelscope.Actor {
		return kernelscope.Actor{Kind: kernelscope.User, ID: id}
	}
	system := kernelscope.Actor{Kind: kernelscope.System}
	for _, tc := range []struct {
		name    string
		tenant  kernelscope.TenantID
		actor   kernelscope.Actor
		read    uint
		granted map[kernelscope.ActorID]bool
		allowed bool
		calls   int
	}{
		{"user with grant", 1, user(5), 5, map[kernelscope.ActorID]bool{5: true}, true, 1},
		{"another account named", 1, user(5), 6, map[kernelscope.ActorID]bool{6: true}, false, 0},
		{"user without grant", 1, user(5), 5, map[kernelscope.ActorID]bool{6: true}, false, 1},
		{"anonymous", 1, kernelscope.Actor{}, 5, map[kernelscope.ActorID]bool{5: true}, false, 0},
		{"system (open mode)", 1, system, 0, map[kernelscope.ActorID]bool{0: true}, true, 1},
		{"system naming an account", 1, system, 5, map[kernelscope.ActorID]bool{5: true}, false, 0},
		{"installation scope", 0, user(5), 5, map[kernelscope.ActorID]bool{5: true}, false, 0},
	} {
		calls := 0
		ctx := kernelscope.With(context.Background(), kernelscope.Scope{Tenant: tc.tenant, Actor: tc.actor})
		s := &CurrentProfile{Allows: func(asked context.Context, permission string, _ ...subject.Ref) (bool, error) {
			calls++
			if kernelscope.From(asked).Actor != tc.actor || permission != profileAbility {
				t.Errorf("%s: asked for %+v / %s", tc.name, kernelscope.From(asked).Actor, permission)
			}
			return tc.granted[kernelscope.From(asked).Actor.ID], nil
		}}
		_, err := s.authorize(ctx, corecontracts.ReadActor{UserID: tc.read})
		if tc.allowed != (err == nil) || (!tc.allowed && !errors.Is(err, corecontracts.ErrReadAccessDenied)) || calls != tc.calls {
			t.Errorf("%s: err=%v calls=%d", tc.name, err, calls)
		}
	}
}
