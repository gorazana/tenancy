package props

// SelfProfilePage contains the resolved tenant's public profile only.
type SelfProfilePage struct {
	Name         string        `json:"name"`
	Path         string        `json:"path"`
	LogoURL      string        `json:"logo_url"`
	Editable     bool          `json:"editable"`
	Profile      TenantProfile `json:"profile"`
	ProfileForm  TenantProfile `json:"profile_form"`
	ProfileEmpty bool          `json:"profile_empty"`
	AddressLines []string      `json:"address_lines"`
}
