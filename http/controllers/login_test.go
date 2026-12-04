package controllers

import (
	"errors"
	"testing"

	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/module"
)

func TestLoginDestinationUsesTheRegisteredRouteKey(t *testing.T) {
	for _, path := range []string{"/sign-in", "/sessions/start"} {
		got, err := loginDestination(map[string]module.NamedRoute{"auth.login": {Method: "GET", Path: path}}, nil)
		if err != nil || got != path {
			t.Fatalf("registered login = %q, %v", got, err)
		}
	}
}

func TestLoginDestinationFailsClosedForUnavailableRoutes(t *testing.T) {
	cause := errors.New("private registry diagnostic")
	for _, test := range []struct {
		name   string
		routes map[string]module.NamedRoute
		err    error
	}{
		{"missing", nil, nil},
		{"wrong_method", map[string]module.NamedRoute{"auth.login": {Method: "POST", Path: "/sessions"}}, nil},
		{"required_parameter", map[string]module.NamedRoute{"auth.login": {Method: "GET", Path: "/sessions/{realm}", Params: []string{"realm"}}}, nil},
		{"registry_failure", nil, cause},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := loginDestination(test.routes, test.err)
			if got != "" || errs.KindOf(err) != errs.Unavailable {
				t.Fatalf("unsafe login destination = %q, %v", got, err)
			}
			if test.err != nil && (!errors.Is(err, cause) || err.Error() == cause.Error()) {
				t.Fatal("registry cause was lost or exposed")
			}
		})
	}
}
