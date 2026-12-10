package db

import (
	"fmt"
	"time"
)

// Stored timestamps are RFC3339 in UTC, truncated to the second. The fixed
// width makes lexicographic order match chronological order, so range queries
// are plain string comparisons.
func formatTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

func parseTime(value string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("db: parse time %q: %w", value, err)
	}
	return t, nil
}

// dayBounds returns the UTC instants that delimit one local day. Day logic is
// always resolved through a location, never through string slicing.
func dayBounds(now time.Time, loc *time.Location) (start, end time.Time) {
	y, m, d := now.In(loc).Date()
	start = time.Date(y, m, d, 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

// dayKey is the storage key for a diary day: YYYY-MM-DD in local time.
func dayKey(day time.Time, loc *time.Location) string {
	return day.In(loc).Format("2006-01-02")
}

// parseDayKey reverses dayKey, returning local midnight for that date.
func parseDayKey(key string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", key, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("db: parse day %q: %w", key, err)
	}
	return t, nil
}
