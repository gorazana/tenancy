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
	// OwnerInvitation reports the owner invitation when an owner was named
	// (ADR-23 R62.3).
	OwnerInvitation *APIOwnerInvitation `json:"owner_invitation,omitempty"`
	// Warning says the tenant's permissions were not installed.
	Warning string `json:"warning,omitempty"`
}

// APIOwnerInvitation is the owner invitation of a creation. Link is the
// one-time invitation link, returned to a person only and in this response
// only; a Service credential never receives it (ADR-23 R62.1).
type APIOwnerInvitation struct {
	Status    string `json:"status"`
	Email     string `json:"email"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Link      string `json:"link,omitempty"`
	Reason    string `json:"reason,omitempty"`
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
