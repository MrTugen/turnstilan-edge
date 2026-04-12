package edgetime

import (
	"regexp"
	"testing"
	"time"
)

func TestNowSQLFormat(t *testing.T) {
	got := NowSQL()
	re := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)
	if !re.MatchString(got) {
		t.Errorf("NowSQL() = %q, want match %s", got, re)
	}
}

func TestFormatSQLFixed(t *testing.T) {
	at := time.Date(2024, 1, 31, 12, 34, 56, 789_000_000, time.UTC)
	if got := FormatSQL(at); got != "2024-01-31T12:34:56.789Z" {
		t.Errorf("FormatSQL() = %q", got)
	}
}

func TestCloudTimeFormat(t *testing.T) {
	at := time.Date(2024, 1, 31, 12, 34, 56, 0, time.UTC)
	if got := FormatCloudTime(at); got != "2024-01-31 12:34:56" {
		t.Errorf("FormatCloudTime() = %q", got)
	}
}

func TestCloudTimeIsUTCNotLocal(t *testing.T) {
	// Pin a time at 23:30 in UTC; an Oslo-local formatter would render it as
	// 00:30 the next day. CloudTime must give the UTC slice (preserving
	// JS behaviour).
	at := time.Date(2024, 6, 15, 23, 30, 0, 0, time.UTC)
	if got := FormatCloudTime(at); got != "2024-06-15 23:30:00" {
		t.Errorf("FormatCloudTime() = %q, expected UTC wall clock", got)
	}
}

func TestIsNightLocked(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skipf("Europe/Oslo timezone unavailable: %v", err)
	}
	cases := []struct {
		name string
		hour int
		want bool
	}{
		{"07:59 still locked", 7, true},
		{"08:00 unlocked", 8, false},
		{"15:00 unlocked", 15, false},
		{"22:59 unlocked", 22, false},
		{"23:00 locked", 23, true},
		{"00:30 locked", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Date(2024, 6, 15, tc.hour, 30, 0, 0, loc)
			if got := IsNightLocked(true, at); got != tc.want {
				t.Errorf("IsNightLocked(true, %s) = %v, want %v", at, got, tc.want)
			}
		})
	}
}

func TestIsNightLockedRuleFalse(t *testing.T) {
	// When the rule is disabled, the function must return false regardless of
	// the hour.
	at := time.Date(2024, 6, 15, 3, 0, 0, 0, time.UTC)
	if IsNightLocked(false, at) {
		t.Error("IsNightLocked(false, ...) should always be false")
	}
}

func TestParseEventTimeSpaceSeparator(t *testing.T) {
	got := ParseEventTime("2024-01-31 12:34:56")
	want := time.Date(2024, 1, 31, 12, 34, 56, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("ParseEventTime = %s, want %s", got, want)
	}
}

func TestParseEventTimeRFC3339(t *testing.T) {
	got := ParseEventTime("2024-01-31T12:34:56Z")
	want := time.Date(2024, 1, 31, 12, 34, 56, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("ParseEventTime = %s, want %s", got, want)
	}
}

func TestParseEventTimeFallback(t *testing.T) {
	// Empty and malformed inputs both fall back to time.Now() (just verify
	// we get a non-zero time without panicking).
	if ParseEventTime("").IsZero() {
		t.Error("ParseEventTime(empty) returned zero time")
	}
	if ParseEventTime("not a date").IsZero() {
		t.Error("ParseEventTime(garbage) returned zero time")
	}
}
