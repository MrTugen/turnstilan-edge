package rfid

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"  ", ""},
		{"AA:BB:CC", "aabbcc"},
		{"  Aa Bb-CC ", "aabbcc"},
		{"0xDEADBEEF", "0deadbeef"}, // strips the 'x' but keeps hex digits
		{"zzz", ""},
		{"04 A1-B2 C3 D4 E5 F6", "04a1b2c3d4e5f6"},
	}
	for _, tc := range cases {
		got := Normalize(tc.in)
		if got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDisplay(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"AABBCC", "aa:bb:cc"},
		{"04a1b2c3d4e5f6", "04:a1:b2:c3:d4:e5:f6"},
		{"a", "a"},
		{"abc", "ab:c"},
	}
	for _, tc := range cases {
		got := Display(tc.in)
		if got != tc.want {
			t.Errorf("Display(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
