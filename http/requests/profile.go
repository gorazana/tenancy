package requests

import (
	contractshttp "github.com/goravel/framework/contracts/http"
	"github.com/gorazana/tenancy/domain"
)

// ParseProfile accepts only optional presentation fields; routing, ownership,
// licence and placement fields cannot be changed through this form.
func ParseProfile(ctx contractshttp.Context) domain.Profile {
	r := ctx.Request()
	return domain.Profile{Contact: r.Input("contact"), Motto: r.Input("motto"), Phone: r.Input("phone"), Email: r.Input("email"), Website: r.Input("website"), Address: r.Input("address"), City: r.Input("city"), Region: r.Input("region"), PostalCode: r.Input("postal_code"), Country: r.Input("country")}
}
