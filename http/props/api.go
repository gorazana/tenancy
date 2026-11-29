package props

import "github.com/gorazana/tenancy/domain"

// APITenant preserves the existing tenant and domain projection order.
type APITenant struct {
	domain.Tenant
	PrimaryDomain string          `json:"primary_domain"`
	Domains       []domain.Domain `json:"domains"`
}
type APITenants struct {
	Tenants []APITenant `json:"tenants"`
}
type APITenantRecord struct {
	Tenant APITenant `json:"tenant"`
}
type APICreatedTenant struct {
	Tenant *domain.Tenant `json:"tenant"`
}
type APITenantSummary struct {
	ID     uint   `json:"id"`
	Name   string `json:"name"`
	Slug   string `json:"slug"`
	Status string `json:"status"`
}
type APIMemberships struct {
	Tenants []APITenantSummary `json:"tenants"`
}
type APISelection struct {
	Tenant APITenantSummary `json:"tenant"`
}
