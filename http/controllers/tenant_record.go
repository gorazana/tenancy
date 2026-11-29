package controllers

import (
	"time"

	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
)

// recordInput is everything the tenant record page may show. recordPage
// decides what reaches the browser.
type recordInput struct {
	Details              contracts.TenantDetails
	Profile              domain.Profile
	ProfileForm          props.TenantProfile
	Can                  props.TenantAbilities
	Shared               string
	Path, Tab            string
	Tabs                 []props.RecordTab
	LogoURL              string
	SiteURL              string
	OldHost              string
	OwnerName            string
	OwnerEmail           string
	OwnerReady           bool
	OwnerInvitationReady bool
	// Owner is the provisioned owner (people tab only); OwnerPassword is a
	// generated password shown on this one render after create or reset.
	Owner            *props.TenantOwner
	OwnerPassword    string
	OwnerUnavailable bool
	StatusOptions    []props.Option
	Checks           []props.SetupCheck
	DatabaseAlerts   *props.Alert
	// Database is shown only on the database tab, to operators who may
	// migrate or transfer.
	Database props.TenantDatabase
}

// recordPage builds the tenant record props. Connections, the logo's storage
// path and database metadata outside its authorized tab never cross it.
func recordPage(in recordInput) props.TenantPage {
	tenant := in.Details.Tenant
	busy := in.Details.Restoring || tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != ""
	page := props.TenantPage{
		Path: in.Path, Tab: in.Tab, Tabs: in.Tabs, Restoring: in.Details.Restoring,
		Name: tenant.Name, Slug: tenant.Slug, Status: tenant.Status, LicenseStatus: tenant.LicenseStatus,
		LicenseStartsAt: day(tenant.LicenseStartsAt), LicenseEndsAt: day(tenant.LicenseEndsAt),
		LogoURL: in.LogoURL, SiteURL: in.SiteURL, Isolated: tenant.Connection != in.Shared, PlatformSite: tenant.PlatformSite(), Busy: busy, Archived: tenant.Status == domain.StatusArchived,
		Can: in.Can, Domains: []props.TenantDomain{}, Operators: []props.TenantOperator{},
		Profile: profileProps(in.Profile), ProfileForm: in.ProfileForm, ProfileEmpty: in.Profile.Empty(), AddressLines: addressLines(in.Profile),
		StatusOptions: in.StatusOptions, OldHost: in.OldHost, OwnerName: in.OwnerName, OwnerEmail: in.OwnerEmail, OwnerReady: in.OwnerReady,
		OwnerInvitationReady: in.OwnerInvitationReady,
		Owner:                in.Owner, OwnerUnavailable: in.OwnerUnavailable,
		Checks: in.Checks, ChecksTotal: len(in.Checks), DatabaseAlerts: in.DatabaseAlerts,
	}
	if in.OwnerPassword != "" && in.Owner != nil {
		page.OneTimeReveal = &props.OneTimeReveal{Name: in.Owner.Name, Email: in.Owner.Email, Value: in.OwnerPassword}
	}
	for _, domain := range in.Details.Domains {
		page.Domains = append(page.Domains, props.TenantDomain{Host: domain.Host, Primary: domain.Primary})
	}
	for _, operator := range in.Details.Operators {
		page.Operators = append(page.Operators, props.TenantOperator{Name: operator.Name, Email: operator.Email})
	}
	for _, check := range in.Checks {
		if check.Done {
			page.ChecksDone++
		}
	}
	page.Live = len(in.Checks) > 0 && page.ChecksDone == len(in.Checks)
	page.Editable = page.Can.Update && !page.Busy && !page.Archived
	page.OwnerInvitationReady = page.OwnerInvitationReady && page.Can.ProvisionOwner && page.OwnerReady && page.Tab == "people"
	if page.LicenseStatus == "" {
		page.LicenseStatus = domain.LicenseActive
	}
	if in.Details.Tier != nil {
		page.TierName = in.Details.Tier.Name
	}
	if page.Tab == "database" && (page.Can.Migrate || page.Can.Transfer) {
		database := in.Database
		database.Pending, database.Cleanup = tenant.PendingConnection != "", tenant.CleanupConnection != ""
		page.Database = &database
	}
	return page
}

// profileProps copies the public profile fields; the logo's storage path stays server-side.
func profileProps(p domain.Profile) props.TenantProfile {
	return props.TenantProfile{Contact: p.Contact, Motto: p.Motto, Phone: p.Phone, Email: p.Email, Website: p.Website,
		Address: p.Address, City: p.City, Region: p.Region, PostalCode: p.PostalCode, Country: p.Country}
}

func day(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}
