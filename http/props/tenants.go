package props

import corehttp "github.com/gorazana/core/http"

// TenantsPage is an allowlist of directory presentation data. Storage profiles,
// pending connections, database IDs and persistence records never cross it.
type TenantsPage struct {
	Rows           []TenantRow    `json:"rows"`
	Query          string         `json:"query"`
	PerPage        int            `json:"per_page"`
	Filtered       bool           `json:"filtered"`
	CanCreate      bool           `json:"can_create"`
	CanViewTiers   bool           `json:"can_view_tiers"`
	ListURL        string         `json:"list_url"`
	CreateURL      string         `json:"create_url"`
	FilterMenu     FilterMenu     `json:"filter_menu"`
	FilterChips    []Link         `json:"filter_chips"`
	Columns        []Column       `json:"columns"`
	Pagination     corehttp.Pager `json:"pagination"`
	DatabaseAlerts *Alert         `json:"database_alerts,omitempty"`
	Drawer         *TenantDrawer  `json:"drawer,omitempty"`
}
type TenantRow struct {
	ID            uint   `json:"id"`
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Status        string `json:"status"`
	LicenseStatus string `json:"license_status"`
	LicenseEndsAt string `json:"license_ends_at"`
	TierName      string `json:"tier_name"`
	Isolated      bool   `json:"isolated"`
	// PlatformSite marks the reserved tenant holding the platform's public site.
	PlatformSite bool     `json:"platform_site"`
	ViewURL      string   `json:"view_url"`
	Menu         []Action `json:"menu"`
}
type Action struct {
	Label        string            `json:"label"`
	Glyph        string            `json:"glyph,omitempty"`
	Href         string            `json:"href,omitempty"`
	Action       string            `json:"action,omitempty"`
	Intent       string            `json:"intent,omitempty"`
	Separator    bool              `json:"separator,omitempty"`
	Confirm      string            `json:"confirm,omitempty"`
	ConfirmLabel string            `json:"confirmLabel,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
}
type Link struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}
type Column struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}
type Option struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Selected bool   `json:"selected"`
}
type FilterGroup struct {
	Legend  string   `json:"legend"`
	Name    string   `json:"name"`
	Options []Option `json:"options"`
}
type FilterMenu struct {
	Label  string        `json:"label"`
	Glyph  string        `json:"glyph"`
	Form   string        `json:"form"`
	Count  int           `json:"count"`
	Clear  string        `json:"clear"`
	Groups []FilterGroup `json:"groups"`
}
type Alert struct {
	Tone    string      `json:"tone"`
	Role    string      `json:"role"`
	Title   string      `json:"title"`
	Message string      `json:"message"`
	Items   []AlertItem `json:"items"`
}
type AlertItem struct {
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Href   string `json:"href"`
}
type TenantDrawer struct {
	Creating       bool           `json:"creating"`
	Action         string         `json:"action"`
	CloseURL       string         `json:"close_url"`
	Form           TenantForm     `json:"form"`
	TierOptions    []Option       `json:"tier_options"`
	LicenseOptions []Option       `json:"license_options"`
	CanIsolate     bool           `json:"can_isolate"`
	Servers        []ServerOption `json:"servers"`
	// OwnerFields offers the optional owner to invite: the operator holds
	// tenancy.owners.manage and an identity provider is bound (ADR-23 R62.3).
	OwnerFields bool `json:"owner_fields"`
}
type TenantForm struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
	// Host is the new tenant's required web address (ADR-23 R62.3).
	Host            string `json:"host"`
	TierCode        string `json:"tier_code"`
	LicenseStatus   string `json:"license_status"`
	LicenseStartsAt string `json:"license_starts_at"`
	LicenseEndsAt   string `json:"license_ends_at"`
	Storage         string `json:"storage"`
	Server          string `json:"server"`
	// OwnerName and OwnerEmail optionally name the owner invited when the
	// tenant is created (ADR-23 R43).
	OwnerName  string `json:"owner_name"`
	OwnerEmail string `json:"owner_email"`
}
type ServerOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}
