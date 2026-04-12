// Package rfid handles RFID tag normalisation, display formatting, and the
// hex → device-decimal encoding used to enroll cards on ACCR turnstiles.
package rfid

import "strings"

// Normalize lower-cases the input, strips every non-hex character, and returns
// "" if nothing is left. The empty case lets callers distinguish "no card"
// from a real value.
//
// Matches the JavaScript `normalizeRfid` semantics from src/rfid.js.
func Normalize(value string) string {
	if value == "" {
		return ""
	}
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Display formats a tag for human display by inserting a colon between every
// pair of hex characters. Returns "" when the value is empty after
// normalisation.
//
// Example: "0a1b2c3d" -> "0a:1b:2c:3d".
func Display(value string) string {
	normalized := Normalize(value)
	if normalized == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(normalized) + len(normalized)/2)
	for i := 0; i < len(normalized); i += 2 {
		end := i + 2
		if end > len(normalized) {
			end = len(normalized)
		}
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(normalized[i:end])
	}
	return b.String()
}
