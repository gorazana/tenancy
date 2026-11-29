package domain

import (
	"errors"
	"testing"
	"time"
)

func TestTenantAccessLicenceTierAndLifecycle(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	for _, tc := range []struct {
		name   string
		tenant Tenant
		want   error
	}{
		{"active without licence data", Tenant{Status: StatusActive}, nil},
		{"licensed", Tenant{Status: StatusActive, LicenseStatus: LicenseActive, LicenseStartsAt: &past, LicenseEndsAt: &future}, nil},
		{"trial", Tenant{Status: StatusActive, LicenseStatus: LicenseTrial}, nil},
		{"expired status", Tenant{Status: StatusActive, LicenseStatus: LicenseExpired}, ErrForbidden},
		{"start future", Tenant{Status: StatusActive, LicenseStartsAt: &future}, ErrForbidden},
		{"end exclusive", Tenant{Status: StatusActive, LicenseEndsAt: &now}, ErrForbidden},
		{"tier disabled", Tenant{Status: StatusActive, TierCode: "tenant"}, ErrForbidden},
		{"tier active", Tenant{Status: StatusActive, TierCode: "tenant", TierActive: true}, nil},
		{"archived", Tenant{Status: StatusArchived}, ErrForbidden},
		{"journal pending", Tenant{Status: StatusActive, PendingConnection: "target"}, ErrBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.tenant.CheckAccessAt(now); !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}
