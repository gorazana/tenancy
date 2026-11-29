package middleware

import (
	"context"
	"errors"
	"strings"
	"testing"

	contractshttp "github.com/goravel/framework/contracts/http"
	mockshttp "github.com/goravel/framework/mocks/http"
	"github.com/stretchr/testify/mock"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/domain"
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
	ctx.EXPECT().Value(mock.Anything).RunAndReturn(func(key any) any {
		if _, ok := key.(tenantKey); ok && tenant {
			return &domain.Tenant{ID: 3}
		}
		return nil
	}).Maybe()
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
		useIdentity(t, errors.Join(errors.New("authentication is required"), corecontracts.ErrUnavailable))
		ctx, request, response := scopeRequest(t, tenant)
		response.EXPECT().Header("Retry-After", "5").Return(response).Once()
		response.EXPECT().Header("Cache-Control", "no-store").Return(response).Once()
		request.EXPECT().AbortWithStatusJson(503, corecontracts.APIErrorResponse{Message: "core.error_body_503"}).Once()
		Scope().Handle(ctx)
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
