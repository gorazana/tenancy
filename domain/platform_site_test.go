package domain

import (
	"errors"
	"testing"
	"time"
)

// The platform-site tenant refuses licence terms that would end its access
// now or later; ordinary tenants are unaffected (R3-REVIEW).
func TestCheckPlatformLicenceRefusesTermsThatEndAccess(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	site := Tenant{Purpose: PurposePlatformSite}
	for name, c := range map[string]struct {
		status, tier string
		starts, ends *time.Time
		want         bool
	}{
		"active":        {status: LicenseActive},
		"no licence":    {},
		"started":       {status: LicenseActive, starts: &past},
		"suspended":     {status: LicenseSuspended, want: true},
		"ends later":    {status: LicenseActive, ends: &future, want: true},
		"ended":         {status: LicenseActive, ends: &past, want: true},
		"starts later":  {status: LicenseActive, starts: &future, want: true},
		"tier assigned": {status: LicenseActive, tier: "standard", want: true},
	} {
		err := site.CheckPlatformLicence(c.status, c.tier, c.starts, c.ends, now)
		if got := errors.Is(err, ErrPlatformSite); got != c.want {
			t.Errorf("%s: refused=%v want %v (%v)", name, got, c.want, err)
		}
	}
	if err := (Tenant{}).CheckPlatformLicence(LicenseSuspended, "standard", &future, &past, now); err != nil {
		t.Fatalf("ordinary tenant refused: %v", err)
	}
}
