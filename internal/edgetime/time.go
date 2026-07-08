// Package edgetime centralises the timestamp formats used across the edge
// daemon. It exists as a separate package so the JS-compatible formatting
// rules live in exactly one place.
package edgetime

import "time"

// NowSQL returns the current time as a UTC ISO 8601 string with millisecond
// precision and a trailing `Z`. This matches JavaScript's
// `new Date().toISOString()` and is the format stored in every SQLite
// timestamp column.
//
// Example: 2024-01-31T12:34:56.789Z
func NowSQL() string {
	return FormatSQL(time.Now())
}

// FormatSQL formats t in the same shape as NowSQL.
func FormatSQL(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// CloudTime returns the current time formatted for the ACCR device protocol.
//
// The Node.js implementation produces this string with
// `new Date().toISOString().slice(0,19).replace("T"," ")`, which yields a
// space-separated UTC wall-clock timestamp such as "2024-01-31 12:34:56".
// We preserve that exact behaviour (UTC, not local) so device-side behaviour
// does not change at the cutover.
func CloudTime() string {
	return FormatCloudTime(time.Now())
}

// FormatCloudTime formats t in the same shape as CloudTime.
func FormatCloudTime(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05")
}

// IsNightLocked returns true when an exit should be blocked because the
// participant has the night-lock access rule and the local time is in the
// 23:00–07:00 window.
//
// The check uses the local timezone — operators must ensure the host TZ (or
// the systemd `TZ=` env var) matches the venue's local time.
func IsNightLocked(accessRule bool, eventTime time.Time) bool {
	if !accessRule {
		return false
	}
	hour := eventTime.Local().Hour()
	return hour >= 23 || hour < 7
}

// ParseEventTime parses a timestamp coming from an ACCR device. ACCR uses the
// "YYYY-MM-DD HH:MM:SS" format; we also accept ISO 8601 with a `T` separator.
// On any failure (empty input, malformed string), the current time is
// returned, matching the JS fallback semantics.
func ParseEventTime(value string) time.Time {
	if value == "" {
		return time.Now()
	}
	if t, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t
	}
	return time.Now()
}
