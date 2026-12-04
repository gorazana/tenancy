package controllers

import (
	contractshttp "github.com/goravel/framework/contracts/http"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/core/kernel/errs"
	"github.com/gorazana/core/module"
)

func unauthenticatedResponse(ctx contractshttp.Context) contractshttp.Response {
	routes, err := corehttp.ClientRoutes(facades.App())
	destination, err := loginDestination(routes, err)
	if err != nil {
		return corehttp.ErrorResponse(ctx, err)
	}
	return corehttp.UnauthorizedResponse(ctx, corehttp.ResponseOptions{Redirect: destination, Namespace: "auth"})
}

func loginDestination(routes map[string]module.NamedRoute, sourceError error) (string, error) {
	const code = "tenancy.auth.login_unavailable"
	if sourceError != nil {
		return "", errs.Wrap(sourceError, errs.Unavailable, code)
	}
	login, ok := routes["auth.login"]
	if !ok || login.Method != "GET" {
		return "", errs.New(errs.Unavailable, code, "")
	}
	destination, err := login.Build(nil, nil)
	if err != nil {
		return "", errs.Wrap(err, errs.Unavailable, code)
	}
	if destination == "" {
		return "", errs.New(errs.Unavailable, code, "")
	}
	return destination, nil
}
