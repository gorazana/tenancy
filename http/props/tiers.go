package props

type TiersPage struct {
	Rows      []TierRow   `json:"rows"`
	Search    string      `json:"search"`
	Total     int         `json:"total"`
	CanCreate bool        `json:"can_create"`
	Columns   []Column    `json:"columns"`
	Drawer    *TierDrawer `json:"drawer,omitempty"`
	// Related are the other apps' per-tier pages (contents, prices) the
	// operator may open: together with this page they are "Tiers & plans".
	Related []RelatedLink `json:"related"`
}

// RelatedLink is a link to another module's page, resolved on the server.
type RelatedLink struct {
	Label string `json:"label"`
	Href  string `json:"href"`
	Glyph string `json:"glyph"`
}
type TierRow struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Active      bool     `json:"active"`
	ServerLabel string   `json:"server_label"`
	Menu        []Action `json:"menu"`
}
type TierDrawer struct {
	Editing  bool           `json:"editing"`
	Action   string         `json:"action"`
	CloseURL string         `json:"close_url"`
	Form     TierForm       `json:"form"`
	Servers  []ServerOption `json:"servers"`
}
type TierForm struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
	Server      string `json:"server"`
}
