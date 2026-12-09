package usecases

import (
	"context"
	"errors"
	"testing"

	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/domain"
)

// ADR-23 R59.8.2: who may create a tenant, and when OperatorID may be 0.
func TestCreatorRules(t *testing.T) {
	// Core puts System in a command's scope (ADR-23 R59.10); only a test
	// builds it, with scope.With.
	as := func(actor kernelscope.Actor) context.Context {
		return kernelscope.With(context.Background(), kernelscope.Scope{Actor: actor})
	}
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		owner uint
		want  error
	}{
		{"system without operator", as(kernelscope.Actor{Kind: kernelscope.System}), 0, nil},
		{"system naming an operator", as(kernelscope.Actor{Kind: kernelscope.System}), 5, nil},
		{"user without operator", as(kernelscope.Actor{Kind: kernelscope.User, ID: 5}), 0, domain.ErrInvalid},
		{"user as owner", as(kernelscope.Actor{Kind: kernelscope.User, ID: 5}), 5, nil},
		{"support", as(kernelscope.Actor{Kind: kernelscope.Support, ID: 7, OnBehalfOf: 9}), 9, domain.ErrForbidden},
		{"service", as(kernelscope.Actor{Kind: kernelscope.Service, ID: 3}), 3, domain.ErrForbidden},
		{"anonymous", context.Background(), 1, domain.ErrForbidden},
	} {
		if err := creator(tc.ctx, tc.owner); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}
