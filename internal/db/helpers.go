package db

import "time"

const timeFormat = time.RFC3339

// sqliteDateTimeFormat es el formato que usa SQLite datetime('now'):
// "2006-01-02 15:04:05" (sin T, sin timezone, siempre UTC).
const sqliteDateTimeFormat = "2006-01-02 15:04:05"

// parseTime intenta primero RFC3339 (formato de last_run_at),
// luego cae al formato de SQLite datetime (created_at).
func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(timeFormat, s)
	if err == nil {
		return t, nil
	}
	return time.Parse(sqliteDateTimeFormat, s)
}

func parseTimePtr(s *string) *time.Time {
	if s == nil {
		return nil
	}
	t, err := parseTime(*s)
	if err != nil {
		return nil
	}
	return &t
}

func timeNow() time.Time {
	return time.Now()
}
