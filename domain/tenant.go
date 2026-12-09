package domain

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	StatusActive     = "active"
	StatusSuspended  = "suspended"
	StatusMoving     = "moving"
	StatusArchived   = "archived"
	LicenseActive    = "active"
	LicenseTrial     = "trial"
	LicenseSuspended = "suspended"
	LicenseExpired   = "expired"
)

var (
	ErrNotFound          = errors.New("tenant not found")
	ErrForbidden         = errors.New("tenant access denied")
	ErrRestoreInProgress = errors.New("tenant restore is in progress")
	ErrBusy              = errors.New("tenant is unavailable while storage is moving")
	ErrConflict          = errors.New("tenant state conflict")
	ErrConnectionInUse   = errors.New("tenant database connection is already assigned")
	ErrInvalid           = errors.New("invalid tenant input")
	// ErrLockCapacity reports that every PostgreSQL lock session of this
	// process stayed in use for the configured wait (PERF-004). It is an
	// infrastructure condition, never a tenant state: retry later.
	ErrLockCapacity = errors.New("tenant lock capacity is exhausted")
	// ErrLockUpgrade refuses a lock request that its own call chain could
	// never obtain: an exclusive request for a key the chain already holds,
	// or any request for a key it holds exclusively. Waiting would block on
	// the caller's own hold until its context ended.
	ErrLockUpgrade = errors.New("tenant lock is already held by this operation")
	// ErrPrimaryDomain refuses removing the primary domain while the tenant
	// has others: an operator makes another domain primary first.
	ErrPrimaryDomain = fmt.Errorf("%w: the primary domain cannot be removed while other domains remain", ErrConflict)
	// ErrPlatformSite refuses archiving, suspending or withdrawing the licence
	// of the reserved tenant that holds the platform's public site.
	ErrPlatformSite = fmt.Errorf("%w: the platform site tenant is reserved for the public site", ErrConflict)
	// ErrHostTaken refuses a host that is already bound to a tenant.
	ErrHostTaken = fmt.Errorf("%w: the host is bound to another tenant", ErrConflict)
)

// PurposePlatformSite marks the one reserved internal tenant whose primary
// CMS site the landlord hosts serve (CMS-PLAT-01). Ordinary tenants have no
// purpose.
const PurposePlatformSite = "platform_site"

type Tier struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
}

// Domain is one exact host of a tenant. Exactly one domain of a tenant with
// domains is primary: its canonical host for links built outside a request.
type Domain struct {
	Host    string `json:"host"`
	Primary bool   `json:"primary"`
}
type Operator struct {
	UserID uint   `json:"user_id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
}

type Tenant struct {
	TierCode          string     `json:"tier_code"`
	TierActive        bool       `json:"-"`
	LicenseStatus     string     `json:"license_status"`
	LicenseStartsAt   *time.Time `json:"license_starts_at"`
	LicenseEndsAt     *time.Time `json:"license_ends_at"`
	ArchivedAt        *time.Time `json:"archived_at"`
	ID                uint       `json:"id"`
	Name              string     `json:"name"`
	Slug              string     `json:"slug"`
	Status            string     `json:"status"`
	Connection        string     `json:"connection"`
	Version           uint64     `json:"version"`
	PendingConnection string     `json:"-"`
	CleanupConnection string     `json:"-"`
	// Purpose is empty for ordinary tenants; PurposePlatformSite marks the
	// reserved platform-site tenant.
	Purpose string `json:"purpose,omitempty"`
}

// PlatformSite reports whether the tenant is the reserved platform-site tenant.
func (t Tenant) PlatformSite() bool { return t.Purpose == PurposePlatformSite }

// CheckPlatformLicence refuses, for the platform-site tenant, licence terms
// that would take the public site offline now or later (CheckAccessAt): a
// withdrawn status, a licence end date, a start date after now, or a tier
// (which may be deactivated).
func (t Tenant) CheckPlatformLicence(status, tier string, startsAt, endsAt *time.Time, now time.Time) error {
	if !t.PlatformSite() {
		return nil
	}
	if (status != "" && status != LicenseActive && status != LicenseTrial) || tier != "" || endsAt != nil || (startsAt != nil && now.Before(*startsAt)) {
		return ErrPlatformSite
	}
	return nil
}

func NormalizeSlug(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > 63 || value[0] == '-' || value[len(value)-1] == '-' {
		return "", ErrInvalid
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return "", ErrInvalid
		}
	}
	return value, nil
}

// NormalizeHost accepts an HTTP host, not a URL. Ports are ignored for exact
// domain resolution; forwarded headers and wildcard domains are never trusted.
func NormalizeHost(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "/\\@?#%*\r\n\t ") {
		return "", ErrInvalid
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", ErrInvalid
		}
		value = host
	} else if strings.Contains(value, ":") && net.ParseIP(value) == nil {
		return "", ErrInvalid
	}
	value = strings.TrimSuffix(strings.ToLower(value), ".")
	if ip := net.ParseIP(value); ip != nil {
		return ip.String(), nil
	}
	value, err := idna.Lookup.ToASCII(value)
	if err != nil || len(value) > 253 || value == "" {
		return "", ErrInvalid
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrInvalid
		}
		for _, c := range label {
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return "", ErrInvalid
			}
		}
	}
	return value, nil
}

// CheckAccessAt enforces licence windows as [start,end); unassigned tiers are allowed.
func (t Tenant) CheckAccessAt(now time.Time) error {
	if t.Status == StatusMoving || t.PendingConnection != "" || t.CleanupConnection != "" {
		return ErrBusy
	}
	if t.Status != StatusActive || t.ArchivedAt != nil {
		return ErrForbidden
	}
	if t.LicenseStatus != "" && t.LicenseStatus != LicenseActive && t.LicenseStatus != LicenseTrial {
		return ErrForbidden
	}
	if t.LicenseStartsAt != nil && now.Before(*t.LicenseStartsAt) {
		return ErrForbidden
	}
	if t.LicenseEndsAt != nil && !now.Before(*t.LicenseEndsAt) {
		return ErrForbidden
	}
	if t.TierCode != "" && !t.TierActive {
		return ErrForbidden
	}
	return nil
}

// SlugFromName derives a tenant identifier from its name: accents are folded,
// anything other than letters and digits becomes a hyphen, and the result is
// trimmed to 63 characters. It returns "" when the name has no usable letters.
func SlugFromName(name string) string {
	folded, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), name)
	if err != nil {
		folded = name
	}
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(folded) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			hyphen = false
		case b.Len() > 0 && !hyphen:
			b.WriteByte('-')
			hyphen = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
