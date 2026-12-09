package middleware

import (
	"context"

	contractshttp "github.com/goravel/framework/contracts/http"
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
	corehttp "github.com/gorazana/core/http"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

const SelectionKey = "tenancy.tenant_id"

// Current is the tenant core's core.tenant stage entered for this request
// (tenancy.Tenants.Enter read it under the tenant's lock).
func Current(ctx context.Context) (*domain.Tenant, bool) { return usecases.Entered(ctx) }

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

// Scope requires a tenant request (core's core.tenant stage entered the
// host's tenant) and an authenticated tenant account. Selecting a landlord operator context never authenticates tenant users.
func Scope() contractshttp.Middleware {
	return handler{signature: "tenancy.scope", handle: func(ctx contractshttp.Context) {
		if kernelscope.From(ctx).Tenant == 0 {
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
	userID         = SignedIn
	landlordUserID = SignedInOperator
)

// refuseIdentity answers 401, or 503 with Retry-After when the identity
// could not be resolved because the store is unavailable (PERF-F2): an
// outage never reads as "signed out".
func refuseIdentity(ctx contractshttp.Context, err error) {
	if coredatabase.IsUnavailable(err) || corehttp.Unavailable(ctx) || ctx.Err() != nil {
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
