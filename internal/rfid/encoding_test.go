package rfid

import (
	"errors"
	"testing"
)

func TestHexToDeviceNumberEmpty(t *testing.T) {
	for _, in := range []string{"", "   ", "zzz", "----"} {
		v, ok, err := HexToDeviceNumber(in, FormatWiegand34)
		if err != nil {
			t.Errorf("HexToDeviceNumber(%q): unexpected error %v", in, err)
		}
		if ok || v != 0 {
			t.Errorf("HexToDeviceNumber(%q) = (%d, %v), want (0,false)", in, v, ok)
		}
	}
}

func TestHexToDeviceNumberWiegandFourByte(t *testing.T) {
	// 4-byte UID "0a1b2c3d" → bytes [0x0a 0x1b 0x2c 0x3d]
	// LE32 = 0x3d2c1b0a = 1026731786
	// Both Wiegand variants take the same path for ≤4-byte input.
	want := int64(0x3d2c1b0a)
	for _, f := range []Format{FormatWiegand26, FormatWiegand34} {
		v, ok, err := HexToDeviceNumber("0a1b2c3d", f)
		if err != nil || !ok {
			t.Fatalf("HexToDeviceNumber(0a1b2c3d, %s): err=%v ok=%v", f, err, ok)
		}
		if v != want {
			t.Errorf("HexToDeviceNumber(0a1b2c3d, %s) = %d, want %d", f, v, want)
		}
	}
}

func TestHexToDeviceNumberWiegand26SevenByte(t *testing.T) {
	// 7-byte UID "04a1b2c3d4e5f6"
	// w26 = 0x88 + 0x04*256 + 0xa1*65536
	//     = 136 + 1024 + 10551296 = 10552456
	want := int64(10552456)
	v, ok, err := HexToDeviceNumber("04a1b2c3d4e5f6", FormatWiegand26)
	if err != nil || !ok {
		t.Fatalf("err=%v ok=%v", err, ok)
	}
	if v != want {
		t.Errorf("wiegand26 7-byte = %d, want %d", v, want)
	}
}

func TestHexToDeviceNumberWiegand34SevenByte(t *testing.T) {
	// 7-byte UID "04a1b2c3d4e5f6"
	// w34 = 0x88 + 0x04*256 + 0xa1*65536 + 0xb2*16777216
	//     = 136 + 1024 + 10551296 + 2986344448 = 2996896904
	want := int64(2996896904)
	v, ok, err := HexToDeviceNumber("04a1b2c3d4e5f6", FormatWiegand34)
	if err != nil || !ok {
		t.Fatalf("err=%v ok=%v", err, ok)
	}
	if v != want {
		t.Errorf("wiegand34 7-byte = %d, want %d", v, want)
	}
}

func TestHexToDeviceNumberDefaultIsWiegand34(t *testing.T) {
	v34, _, _ := HexToDeviceNumber("04a1b2c3d4e5f6", FormatWiegand34)
	vDef, _, _ := HexToDeviceNumber("04a1b2c3d4e5f6", "")
	if v34 != vDef {
		t.Errorf("default format = %d, wiegand34 = %d", vDef, v34)
	}
}

func TestHexToDeviceNumberHexUnderLimit(t *testing.T) {
	// 0xff = 255
	v, ok, err := HexToDeviceNumber("ff", FormatHex)
	if err != nil || !ok || v != 255 {
		t.Errorf("hex(ff) = (%d, %v, %v)", v, ok, err)
	}
}

func TestHexToDeviceNumberHexAtJSLimit(t *testing.T) {
	// 2^53 − 1 should be the largest value accepted under "hex" format.
	v, ok, err := HexToDeviceNumber("1fffffffffffff", FormatHex)
	if err != nil || !ok {
		t.Fatalf("err=%v ok=%v", err, ok)
	}
	if v != int64(1<<53-1) {
		t.Errorf("got %d, want %d", v, int64(1<<53-1))
	}
}

func TestHexToDeviceNumberHexOverJSLimit(t *testing.T) {
	// 2^53 must be rejected to preserve JS Number.MAX_SAFE_INTEGER bound.
	_, _, err := HexToDeviceNumber("20000000000000", FormatHex)
	if err == nil {
		t.Fatal("expected ErrTooLarge")
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want wraps ErrTooLarge", err)
	}
}

func TestHexToDeviceNumberOddLength(t *testing.T) {
	// Odd-length hex is left-padded with a zero. "abc" → bytes [0x0a, 0xbc].
	// ≤4 bytes ⇒ LE32 = 0xbc*256 + 0x0a = 48138
	v, ok, _ := HexToDeviceNumber("abc", FormatWiegand34)
	if !ok || v != int64(0xbc*256+0x0a) {
		t.Errorf("odd-length: got %d", v)
	}
}
