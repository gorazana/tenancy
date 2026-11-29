package domain

import (
	"testing"
	"time"
)

func TestLicenceDurationCalendar(t *testing.T) {
	for _, test := range []struct {
		start, unit string
		count       int
		want        string
	}{
		{"2027-01-31", "months", 1, "2027-02-28"},
		{"2028-01-31", "months", 1, "2028-02-29"},
		{"2028-02-29", "months", 12, "2029-02-28"},
		{"2027-11-30", "months", 3, "2028-02-29"},
		{"2027-08-31", "months", 6, "2028-02-29"},
		{"2028-02-28", "days", 2, "2028-03-01"},
		{"2027-12-31", "days", 1, "2028-01-01"},
	} {
		t.Run(test.start+test.unit, func(t *testing.T) {
			start, _ := time.Parse(time.DateOnly, test.start)
			end, err := (LicenceDuration{Unit: test.unit, Count: test.count}).End(start)
			if err != nil || end.Format(time.DateOnly) != test.want {
				t.Fatalf("end = %v, %v, want %s", end, err, test.want)
			}
		})
	}
}

func TestLicenceDurationRejectsInvalidValues(t *testing.T) {
	start, _ := time.Parse(time.DateOnly, "2028-01-31")
	for _, duration := range []LicenceDuration{{}, {Unit: "days", Count: 0}, {Unit: "days", Count: -1}, {Unit: "days", Count: int(^uint(0) >> 1)}, {Unit: "months", Count: 2}, {Unit: "years", Count: 1}} {
		if _, err := duration.End(start); err == nil {
			t.Fatalf("accepted %+v", duration)
		}
	}
	for _, start := range []time.Time{{}, time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)} {
		if _, err := (LicenceDuration{Unit: "days", Count: 1}).End(start); err == nil {
			t.Fatalf("accepted start %v", start)
		}
	}
}

func TestLicenceDurationValidatesNormalizedStartYear(t *testing.T) {
	for _, start := range []time.Time{
		time.Date(1, 1, 1, 0, 30, 0, 0, time.FixedZone("east", 3600)),
		time.Date(9999, 12, 31, 23, 30, 0, 0, time.FixedZone("west", -3600)),
	} {
		if _, err := (LicenceDuration{Unit: "days", Count: 1}).End(start); err == nil {
			t.Fatalf("accepted start outside UTC year range: %v", start.UTC())
		}
	}
	start := time.Date(1, 1, 1, 0, 30, 0, 0, time.FixedZone("west", -3600))
	end, err := (LicenceDuration{Unit: "days", Count: 1}).End(start)
	if err != nil || !end.Equal(time.Date(1, 1, 2, 1, 30, 0, 0, time.UTC)) {
		t.Fatalf("valid UTC boundary = %v, %v", end, err)
	}
}
