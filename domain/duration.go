package domain

import "time"

// LicenceDuration is a tenant's calendar access period, with an exclusive end.
type LicenceDuration struct {
	Unit  string
	Count int
}

// End clamps month presets to the last day of the target month in UTC.
func (d LicenceDuration) End(start time.Time) (time.Time, error) {
	start = start.UTC()
	if start.IsZero() || start.Year() < 1 || start.Year() > 9999 {
		return time.Time{}, ErrInvalid
	}
	var end time.Time
	switch d.Unit {
	case "days":
		if d.Count < 1 || d.Count > 3660000 {
			return time.Time{}, ErrInvalid
		}
		end = start.AddDate(0, 0, d.Count)
	case "months":
		switch d.Count {
		case 1, 3, 6, 12:
		default:
			return time.Time{}, ErrInvalid
		}
		first := time.Date(start.Year(), start.Month()+time.Month(d.Count), 1, start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), time.UTC)
		last := first.AddDate(0, 1, -1).Day()
		end = first.AddDate(0, 0, min(start.Day(), last)-1)
	default:
		return time.Time{}, ErrInvalid
	}
	if end.Year() > 9999 || !end.After(start) {
		return time.Time{}, ErrInvalid
	}
	return end, nil
}
