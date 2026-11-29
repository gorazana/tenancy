package props

// TenantPage deliberately contains no Tenant domain object. Database metadata is
// present only on its authorized, active tab, never in hidden-panel props.
type TenantPage struct {
	Path            string      `json:"path"`
	Tab             string      `json:"tab"`
	Tabs            []RecordTab `json:"tabs"`
	Name            string      `json:"name"`
	Slug            string      `json:"slug"`
	Status          string      `json:"status"`
	LicenseStatus   string      `json:"license_status"`
	LicenseStartsAt string      `json:"license_starts_at"`
	LicenseEndsAt   string      `json:"license_ends_at"`
	TierName        string      `json:"tier_name"`
	LogoURL         string      `json:"logo_url"`
	SiteURL         string      `json:"site_url"`
	Isolated        bool        `json:"isolated"`
	// PlatformSite marks the reserved tenant holding the platform's public
	// site: it cannot be archived or suspended and needs no domain.
	PlatformSite         bool             `json:"platform_site"`
	Restoring            bool             `json:"restoring"`
	Busy                 bool             `json:"busy"`
	Archived             bool             `json:"archived"`
	Editable             bool             `json:"editable"`
	Live                 bool             `json:"live"`
	Can                  TenantAbilities  `json:"can"`
	Domains              []TenantDomain   `json:"domains"`
	Operators            []TenantOperator `json:"operators"`
	Profile              TenantProfile    `json:"profile"`
	ProfileForm          TenantProfile    `json:"profile_form"`
	AddressLines         []string         `json:"address_lines"`
	ProfileEmpty         bool             `json:"profile_empty"`
	StatusOptions        []Option         `json:"status_options"`
	OldHost              string           `json:"old_host"`
	OwnerName            string           `json:"owner_name"`
	OwnerEmail           string           `json:"owner_email"`
	OwnerReady           bool             `json:"owner_ready"`
	OwnerInvitationReady bool             `json:"owner_invitation_ready,omitempty"`
	// Owner is the provisioned tenant owner, read on the people tab only.
	Owner *TenantOwner `json:"owner,omitempty"`
	// OneTimeReveal is the owner's generated temporary password, present on
	// the one render after the owner was created or reset (PWD-01). It is the
	// only credential the page ever receives.
	OneTimeReveal *OneTimeReveal `json:"one_time_reveal,omitempty"`
	// OwnerUnavailable reports that the tenant's store could not be read.
	OwnerUnavailable bool            `json:"owner_unavailable,omitempty"`
	Checks           []SetupCheck    `json:"checks"`
	ChecksDone       int             `json:"checks_done"`
	ChecksTotal      int             `json:"checks_total"`
	DatabaseAlerts   *Alert          `json:"database_alerts,omitempty"`
	Database         *TenantDatabase `json:"database,omitempty"`
}

// OneTimeReveal shows a generated temporary password once, with its account.
type OneTimeReveal struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Value string `json:"value"`
}

// TenantOwner describes the tenant's owner without any credential.
type TenantOwner struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	// Status is the owner account's status (active, inactive, ...).
	Status                 string `json:"status"`
	PasswordChangeRequired bool   `json:"password_change_required"`
}

type TenantAbilities struct {
	Update         bool `json:"update"`
	Archive        bool `json:"archive"`
	AddDomain      bool `json:"add_domain"`
	RemoveDomain   bool `json:"remove_domain"`
	ProvisionOwner bool `json:"provision_owner"`
	Migrate        bool `json:"migrate"`
	Transfer       bool `json:"transfer"`
}
type RecordTab struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Glyph   string `json:"glyph"`
	Href    string `json:"href"`
	Current bool   `json:"current"`
}
type SetupCheck struct {
	Label string `json:"label"`
	Done  bool   `json:"done"`
	Hint  string `json:"hint"`
	Href  string `json:"href"`
}
type TenantDomain struct {
	Host    string `json:"host"`
	Primary bool   `json:"primary"`
}
type TenantOperator struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}
type TenantProfile struct {
	Contact    string `json:"contact"`
	Motto      string `json:"motto"`
	Phone      string `json:"phone"`
	Email      string `json:"email"`
	Website    string `json:"website"`
	Address    string `json:"address"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postal_code"`
	Country    string `json:"country"`
}
type TenantDatabase struct {
	ID                  string         `json:"id"`
	Server              string         `json:"server"`
	Created             string         `json:"created"`
	Servers             []ServerOption `json:"servers"`
	DefaultServer       ServerOption   `json:"default_server"`
	Pending             bool           `json:"pending"`
	Cleanup             bool           `json:"cleanup"`
	TransferTarget      string         `json:"transfer_target"`
	TransferTargetLabel string         `json:"transfer_target_label"`
	Destination         string         `json:"destination"`
	CanRunTransfer      bool           `json:"can_run_transfer"`
	CanIsolate          bool           `json:"can_isolate"`
	SchemaKnown         bool           `json:"schema_known"`
	SchemaPending       int            `json:"schema_pending"`
}
