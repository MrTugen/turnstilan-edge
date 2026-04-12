package rfid

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Format identifies how a hex RFID value is converted to the decimal number
// the ACCR device expects in `record` fields.
type Format string

const (
	FormatWiegand26 Format = "wiegand26"
	FormatWiegand34 Format = "wiegand34"
	FormatHex       Format = "hex"
)

// jsMaxSafeInteger mirrors JavaScript's Number.MAX_SAFE_INTEGER (2^53 − 1).
// We deliberately preserve the JS bound for the "hex" format so behaviour
// matches the previous Node.js implementation byte-for-byte.
const jsMaxSafeInteger int64 = 1<<53 - 1

// ErrTooLarge is returned by HexToDeviceNumber when the "hex" format yields a
// value above jsMaxSafeInteger.
var ErrTooLarge = errors.New("RFID value exceeds MAX_SAFE_INTEGER")

// HexToDeviceNumber converts a hex RFID string into the decimal device number
// for the requested format. It returns (0, false, nil) when the input has no
// hex characters, mirroring the JS `null` return.
//
// For wiegand26 / wiegand34 the conversion is the cascade-tag aware
// little-endian decoding documented in src/device-sync.js.
//
// For "hex", the value is parsed as an arbitrary-precision integer and the JS
// 2^53 − 1 ceiling is enforced; oversized values return ErrTooLarge.
func HexToDeviceNumber(hex string, format Format) (int64, bool, error) {
	cleaned := stripNonHex(hex)
	if cleaned == "" {
		return 0, false, nil
	}

	switch format {
	case FormatWiegand34, "":
		v, ok := wiegand34(cleaned)
		return v, ok, nil
	case FormatWiegand26:
		v, ok := wiegand26(cleaned)
		return v, ok, nil
	case FormatHex:
		bi, ok := new(big.Int).SetString(cleaned, 16)
		if !ok {
			return 0, false, nil
		}
		if bi.Cmp(big.NewInt(jsMaxSafeInteger)) > 0 {
			return 0, false, fmt.Errorf("%w: 0x%s. Use RFID_FORMAT=wiegand26 for ACCR devices with Wiegand readers", ErrTooLarge, cleaned)
		}
		return bi.Int64(), true, nil
	default:
		return 0, false, fmt.Errorf("unknown rfid format: %q", format)
	}
}

// hexToBytes parses a hex string after non-hex characters have been stripped.
// Odd-length input is left-padded with a zero, matching the JS implementation.
func hexToBytes(cleaned string) []byte {
	if cleaned == "" {
		return nil
	}
	if len(cleaned)%2 == 1 {
		cleaned = "0" + cleaned
	}
	out := make([]byte, len(cleaned)/2)
	for i := 0; i < len(out); i++ {
		hi := hexNibble(cleaned[i*2])
		lo := hexNibble(cleaned[i*2+1])
		out[i] = hi<<4 | lo
	}
	return out
}

func hexNibble(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

// wiegand26: see src/device-sync.js. For ≤4-byte UIDs we read the bytes as a
// little-endian 32-bit integer; for 7-byte UIDs we use the cascade tag bytes
// [0x88, UID[0], UID[1], UID[2]] and keep only the lower 24 bits.
func wiegand26(cleaned string) (int64, bool) {
	bytes := hexToBytes(cleaned)
	if len(bytes) == 0 {
		return 0, false
	}
	if len(bytes) <= 4 {
		return leUint32(bytes), true
	}
	// 0x88 + bytes[0]*256 + bytes[1]*65536 — lower 24 bits of LE32.
	return 0x88 + int64(bytes[0])*256 + int64(bytes[1])*65536, true
}

// wiegand34: same as wiegand26 except the 7-byte branch uses the full 32-bit
// LE value (i.e. all four cascade-level bytes).
func wiegand34(cleaned string) (int64, bool) {
	bytes := hexToBytes(cleaned)
	if len(bytes) == 0 {
		return 0, false
	}
	if len(bytes) <= 4 {
		return leUint32(bytes), true
	}
	return 0x88 + int64(bytes[0])*256 + int64(bytes[1])*65536 + int64(bytes[2])*16777216, true
}

// leUint32 reads up to 4 bytes as a little-endian unsigned integer. Matches
// the JS loop `for (let i = bytes.length - 1; i >= 0; i--) value = value*256 + bytes[i]`.
func leUint32(bytes []byte) int64 {
	var v int64
	for i := len(bytes) - 1; i >= 0; i-- {
		v = v*256 + int64(bytes[i])
	}
	return v
}

func stripNonHex(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9',
			r >= 'a' && r <= 'f',
			r >= 'A' && r <= 'F':
			b.WriteRune(r)
		}
	}
	return b.String()
}
