package middleware

import (
	"context"
	"errors"
	contractshttp "github.com/goravel/framework/contracts/http"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/domain"
)

const SelectionKey = "tenancy.tenant_id"

type tenantKey struct{}

func Current(ctx context.Context) (*domain.Tenant, bool) {
	t, ok := ctx.Value(tenantKey{}).(*domain.Tenant)
	return t, ok
}

func LandlordHosts(hosts []string) map[string]bool {
	result := map[string]bool{}
	for _, host := range hosts {
		if value, err := domain.NormalizeHost(host); err == nil {
			result[value] = true
		}
	}
	return result
}
func Secure() contractshttp.Middleware { return corehttp.SecurityHeaders() }

// Scope requires the tenant realm installed by Domains and an authenticated
// tenant account. Selecting a landlord operator context never authenticates tenant users.
func Scope() contractshttp.Middleware {
	return handler{signature: "tenancy.scope", handle: func(ctx contractshttp.Context) {
		if _, ok := Current(ctx); !ok {
			if _, err := landlordUserID(ctx); err != nil {
				refuseIdentity(ctx, err)
				return
			}
			ctx.Request().AbortWithStatusJson(409, contractshttp.Json{"message": "Open your workspace's web address and sign in with your account there."})
			return
		}
		if _, err := userID(ctx); err != nil {
			refuseIdentity(ctx, err)
			return
		}
		ctx.Request().Next()
	}}
}

// Identity seams for tests.
var (
	userID         = corehttp.UserID
	landlordUserID = corehttp.LandlordUserID
)

// refuseIdentity answers 401, or 503 with Retry-After when the identity
// could not be resolved because the store is unavailable (PERF-F2): an
// outage never reads as "signed out".
func refuseIdentity(ctx contractshttp.Context, err error) {
	if errors.Is(err, corecontracts.ErrUnavailable) || corehttp.Unavailable(ctx) || ctx.Err() != nil {
		corehttp.AbortUnavailable(ctx)
		return
	}
	ctx.Request().AbortWithStatus(401)
}

func Allowed(ctx contractshttp.Context, ability string) bool {
	return facades.Gate(ctx).Allows(ability, nil)
}

type handler struct {
	signature string
	handle    func(contractshttp.Context)
}

func (h handler) Handle(ctx contractshttp.Context) { h.handle(ctx) }
func (h handler) Signature() string                { return h.signature }
