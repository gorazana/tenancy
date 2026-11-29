package usecases

import (
	"context"
	"testing"
	"time"

	"github.com/gorazana/tenancy/domain"
)

func TestTenantDurationRecalculatesEndAtApplicationBoundary(t *testing.T) {
	admin := NewAdministration(nil, nil, nil)
	start, _ := time.Parse(time.DateOnly, "2028-02-29")
	forged := start.AddDate(30, 0, 0)
	in := TenantInput{Name: "Alpha", Slug: "alpha", LicenseStartsAt: &start, LicenseEndsAt: &forged, LicenseDuration: &domain.LicenceDuration{Unit: "months", Count: 12}}
	got, err := admin.normalize(context.Background(), in)
	if err != nil || got.LicenseEndsAt.Format(time.DateOnly) != "2029-02-28" {
		t.Fatalf("normalized = %+v, %v", got, err)
	}
	in.LicenseStartsAt = nil
	if _, err := admin.normalize(context.Background(), in); err == nil {
		t.Fatal("duration without start accepted")
	}
	in.LicenseStartsAt = &start
	in.LicenseDuration.Count = 2
	if _, err := admin.normalize(context.Background(), in); err == nil {
		t.Fatal("invalid month preset accepted")
	}
}
