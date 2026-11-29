package domain

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxLogoBytes bounds an uploaded tenant logo.
const MaxLogoBytes = 2 << 20

// Profile is optional public-facing information about a tenant, added after
// the tenant is created: its logo, address and contacts.
type Profile struct {
	Address    string     `json:"address"`
	City       string     `json:"city"`
	Region     string     `json:"region"`
	PostalCode string     `json:"postal_code"`
	Country    string     `json:"country"`
	Phone      string     `json:"phone"`
	Email      string     `json:"email"`
	Website    string     `json:"website"`
	Contact    string     `json:"contact"`
	Motto      string     `json:"motto"`
	LogoPath   string     `json:"-"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

// HasLogo reports whether the tenant has an uploaded logo.
func (p Profile) HasLogo() bool { return p.LogoPath != "" }

// HostLogoPath is the public path that serves the logo of the request host's
// tenant, which its public and sign-in pages show before anyone signs in.
const HostLogoPath = "/tenant-logo"

// LogoVersion identifies the stored logo by the profile's last change.
func (p Profile) LogoVersion() string {
	if p.UpdatedAt == nil {
		return "0"
	}
	return strconv.FormatInt(p.UpdatedAt.Unix(), 10)
}

// HostLogoURL is HostLogoPath versioned by LogoVersion, so a replaced logo is
// fetched again and the versioned URL may be cached.
func (p Profile) HostLogoURL() string { return HostLogoPath + "?v=" + p.LogoVersion() }

// Empty reports whether no profile details were entered.
func (p Profile) Empty() bool {
	return p.Address == "" && p.City == "" && p.Region == "" && p.PostalCode == "" && p.Country == "" && p.Phone == "" && p.Email == "" && p.Website == "" && p.Contact == "" && p.Motto == ""
}

// Normalize trims every field and reports field errors by form name.
func (p Profile) Normalize() (Profile, map[string]string) {
	fields := map[string]*string{"address": &p.Address, "city": &p.City, "region": &p.Region, "postal_code": &p.PostalCode, "country": &p.Country, "phone": &p.Phone, "email": &p.Email, "website": &p.Website, "contact": &p.Contact, "motto": &p.Motto}
	limits := map[string]int{"address": 500, "city": 120, "region": 120, "postal_code": 32, "country": 120, "phone": 40, "email": 254, "website": 255, "contact": 120, "motto": 200}
	errors := map[string]string{}
	for name, value := range fields {
		*value = strings.TrimSpace(*value)
		if len(*value) > limits[name] {
			errors[name] = "Use at most " + itoa(limits[name]) + " characters."
		}
	}
	if p.Email != "" {
		if address, err := mail.ParseAddress(p.Email); err != nil || address.Address != p.Email {
			errors["email"] = "Enter a valid email address."
		}
	}
	if p.Website != "" {
		if !strings.Contains(p.Website, "://") {
			p.Website = "https://" + p.Website
		}
		if parsed, err := url.Parse(p.Website); err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			errors["website"] = "Enter a web address such as https://portal.example.org."
		}
	}
	if p.Phone != "" && strings.Trim(p.Phone, "+0123456789 ()-./") != "" {
		errors["phone"] = "Use digits, spaces and + ( ) - . only."
	}
	return p, errors
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// LogoType identifies an accepted logo image by its content, never by its name:
// PNG, JPEG or WebP. SVG is refused because it can carry script.
func LogoType(data []byte) (extension, mime string, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		extension, mime = "png", "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		extension, mime = "jpg", "image/jpeg"
	default:
		return "", "", false
	}
	// The magic bytes only name the format: the header must also parse, and
	// the picture must stay within MaxLogoSide so a tiny file cannot expand
	// into a huge bitmap where it is shown.
	width, height, err := logoSize(mime, data)
	if err != nil || width < 1 || height < 1 || width > MaxLogoSide || height > MaxLogoSide {
		return "", "", false
	}
	return extension, mime, true
}

// MaxLogoSide bounds each logo dimension in pixels.
const MaxLogoSide = 4096

func logoSize(_ string, data []byte) (int, int, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	return config.Width, config.Height, err
}
