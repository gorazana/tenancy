package middleware

import (
	"context"
	"errors"
	"strings"
	"testing"

	contractshttp "github.com/goravel/framework/contracts/http"
	mockshttp "github.com/goravel/framework/mocks/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/stretchr/testify/mock"
)

func useIdentity(t *testing.T, err error) {
	t.Helper()
	previousUser, previousLandlord := userID, landlordUserID
	fake := func(context.Context) (uint, error) { return 0, err }
	userID, landlordUserID = fake, fake
	t.Cleanup(func() { userID, landlordUserID = previousUser, previousLandlord })
}

// scopeRequest is a JSON request on a resolved tenant host (or not).
func scopeRequest(t *testing.T, tenant bool) (*mockshttp.Context, *mockshttp.ContextRequest, *mockshttp.ContextResponse) {
	t.Helper()
	ctx := mockshttp.NewContext(t)
	// core's core.tenant stage put tenant 3 in scope, or none.
	scoped := context.Background()
	if tenant {
		scoped = kernelscope.WithTenant(scoped, 3)
	}
	ctx.EXPECT().Value(mock.Anything).RunAndReturn(scoped.Value).Maybe()
	ctx.EXPECT().Err().Return(nil).Maybe()
	request := mockshttp.NewContextRequest(t)
	ctx.EXPECT().Request().Return(request).Maybe()
	request.EXPECT().Path().Return("/api/me").Maybe()
	request.EXPECT().Header(mock.Anything).Return("").Maybe()
	request.EXPECT().Header(mock.Anything, mock.Anything).Return("").Maybe()
	response := mockshttp.NewContextResponse(t)
	ctx.EXPECT().Response().Return(response).Maybe()
	return ctx, request, response
}

func TestScopeAnswers503WhenIdentityIsUnavailable(t *testing.T) {
	for _, tenant := range []bool{true, false} {
		useIdentity(t, errors.Join(errors.New("authentication is required"), errs.New(errs.Unavailable, "tenancy.store.unavailable", "tenancy.errors.unavailable")))
		ctx, request, response := scopeRequest(t, tenant)
		response.EXPECT().Header("Retry-After", "5").Return(response).Once()
		response.EXPECT().Header("Cache-Control", "no-store").Return(response).Once()
		request.EXPECT().AbortWithStatusJson(503, corecontracts.APIErrorResponse{Message: "core.error_body_503"}).Once()
		Scope().Handle(ctx)
	}
}

func TestScopeKeepsJoinedStorageOutageAheadOfTypedDenial(t *testing.T) {
	for realm, tenant := range map[string]bool{"tenant": true, "landlord": false} {
		t.Run(realm, func(t *testing.T) {
			useIdentity(t, errors.Join(
				errs.New(errs.Forbidden, "access.denied", "access.denied"),
				errs.New(errs.Unavailable, "tenancy.store.unavailable", "tenancy.errors.unavailable"),
			))
			ctx, request, response := scopeRequest(t, tenant)
			status := 0
			request.EXPECT().AbortWithStatus(mock.Anything).Run(func(code int) { status = code }).Maybe()
			request.EXPECT().AbortWithStatusJson(mock.Anything, mock.Anything).Run(func(code int, _ any) { status = code }).Maybe()
			response.EXPECT().Header("Retry-After", "5").Return(response).Maybe()
			response.EXPECT().Header("Cache-Control", "no-store").Return(response).Maybe()
			Scope().Handle(ctx)
			if status != 503 {
				t.Fatalf("joined typed denial/outage answered %d, want 503", status)
			}
		})
	}
}

func TestScopeAnswers401WhenSignedOut(t *testing.T) {
	useIdentity(t, errors.New("authentication is required"))
	ctx, request, _ := scopeRequest(t, true)
	request.EXPECT().AbortWithStatus(401).Once()
	Scope().Handle(ctx)
}

func TestScopeRealmConflictExplainsWorkspaceSignInWithoutDeveloperTerms(t *testing.T) {
	useIdentity(t, nil)
	ctx, request, _ := scopeRequest(t, false)
	var message string
	request.On("AbortWithStatusJson", 409, mock.Anything).Run(func(args mock.Arguments) {
		body, ok := args.Get(1).(contractshttp.Json)
		if !ok {
			t.Fatalf("conflict response = %T, want JSON message", args.Get(1))
		}
		message, _ = body["message"].(string)
	}).Once()
	Scope().Handle(ctx)
	if strings.Contains(strings.ToLower(message), "tenant") || !strings.Contains(message, "workspace") || !strings.Contains(message, "sign in") {
		t.Fatalf("realm conflict must explain workspace sign-in in everyday words: %q", message)
	}
}
