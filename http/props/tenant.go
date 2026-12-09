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
	PlatformSite  bool             `json:"platform_site"`
	Restoring     bool             `json:"restoring"`
	Busy          bool             `json:"busy"`
	Archived      bool             `json:"archived"`
	Editable      bool             `json:"editable"`
	Live          bool             `json:"live"`
	Can           TenantAbilities  `json:"can"`
	Domains       []TenantDomain   `json:"domains"`
	Operators     []TenantOperator `json:"operators"`
	Profile       TenantProfile    `json:"profile"`
	ProfileForm   TenantProfile    `json:"profile_form"`
	AddressLines  []string         `json:"address_lines"`
	ProfileEmpty  bool             `json:"profile_empty"`
	StatusOptions []Option         `json:"status_options"`
	OldHost       string           `json:"old_host"`
	OwnerName     string           `json:"owner_name"`
	OwnerEmail    string           `json:"owner_email"`
	OwnerReady    bool             `json:"owner_ready"`
	// OwnerInvitationReady shows the owner invitation form (people tab):
	// an identity provider that may invite is bound (ADR-23 R43).
	OwnerInvitationReady bool `json:"owner_invitation_ready,omitempty"`
	// Owners lists the pending owner invitations and reset links on the
	// people tab, never their links (ADR-23 R62.4).
	Owners *TenantOwners `json:"owners,omitempty"`
	// LinkReveal is a one-time link just issued by this operator, shown on
	// the next page only (ADR-23 R62.1).
	LinkReveal     *LinkReveal     `json:"link_reveal,omitempty"`
	Checks         []SetupCheck    `json:"checks"`
	ChecksDone     int             `json:"checks_done"`
	ChecksTotal    int             `json:"checks_total"`
	DatabaseAlerts *Alert          `json:"database_alerts,omitempty"`
	Database       *TenantDatabase `json:"database,omitempty"`
}

type TenantAbilities struct {
	Update       bool `json:"update"`
	Archive      bool `json:"archive"`
	AddDomain    bool `json:"add_domain"`
	RemoveDomain bool `json:"remove_domain"`
	// ManageOwners offers the people tab's owner invitation and link
	// actions (tenancy.owners.manage, ADR-23 R62.4).
	ManageOwners bool `json:"manage_owners"`
	Migrate      bool `json:"migrate"`
	Transfer     bool `json:"transfer"`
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

// TenantOwners are a tenant's pending owner links, without their secrets.
type TenantOwners struct {
	Invitations []PendingOwnerLink `json:"invitations"`
	Resets      []PendingOwnerLink `json:"resets"`
}

// PendingOwnerLink is one pending owner link: who it is for, when it
// expires and whether the issuing call emailed it (ADR-23 R64.3 §4). The
// link itself is never listed.
type PendingOwnerLink struct {
	Account   uint64 `json:"account"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	IssuedAt  string `json:"issued_at"`
	ExpiresAt string `json:"expires_at"`
	Mailed    bool   `json:"mailed"`
}

// LinkReveal shows a one-time invitation or reset link once to the operator
// who issued it (ADR-23 R62.1).
type LinkReveal struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	Purpose   string `json:"purpose"`
	URL       string `json:"url"`
	ExpiresAt string `json:"expires_at"`
	Mailed    bool   `json:"mailed"`
}
