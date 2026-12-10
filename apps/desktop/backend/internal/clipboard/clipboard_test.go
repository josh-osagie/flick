package clipboard

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"
)

func TestUTF16RoundTripHelpers(t *testing.T) {
	cases := []string{
		"",
		"hello flick",
		"https://example.com/path?a=1&b=2#frag",
		"line1\r\nline2\nline3",
		"Unicode: 日本語 🚀 café — naïve",
	}

	for _, tc := range cases {
		encoded := EncodeUTF16NullTerminated(tc)
		if len(encoded) == 0 || encoded[len(encoded)-1] != 0 {
			t.Fatalf("EncodeUTF16NullTerminated(%q) missing trailing NUL", tc)
		}
		got := DecodeUTF16NullTerminated(encoded)
		if got != tc {
			t.Fatalf("UTF-16 round-trip mismatch: got %q, want %q", got, tc)
		}
	}

	// Trailing garbage after NUL terminator must be ignored.
	withTrailing := append(EncodeUTF16NullTerminated("clean"), 'X', 'Y', 'Z')
	if got := DecodeUTF16NullTerminated(withTrailing); got != "clean" {
		t.Fatalf("DecodeUTF16NullTerminated did not stop at NUL: got %q", got)
	}
}

func TestEncodeDropFilesBinaryLayout(t *testing.T) {
	paths := []string{
		`C:\Users\Joshua\Downloads\Flick\report.pdf`,
		`C:\Users\Joshua\Downloads\Flick\日本語 🚀.png`,
	}

	raw := EncodeDropFiles(paths)
	if len(raw) < 24 {
		t.Fatalf("DROPFILES payload too short: %d bytes", len(raw))
	}

	// Verify exact 20-byte Win32 DROPFILES header.
	pFiles := binary.LittleEndian.Uint32(raw[0:4])
	ptX := binary.LittleEndian.Uint32(raw[4:8])
	ptY := binary.LittleEndian.Uint32(raw[8:12])
	fNC := binary.LittleEndian.Uint32(raw[12:16])
	fWide := binary.LittleEndian.Uint32(raw[16:20])

	if pFiles != 20 {
		t.Fatalf("DROPFILES.pFiles = %d, want 20", pFiles)
	}
	if ptX != 0 || ptY != 0 {
		t.Fatalf("DROPFILES.pt = (%d, %d), want (0, 0)", ptX, ptY)
	}
	if fNC != 0 {
		t.Fatalf("DROPFILES.fNC = %d, want 0", fNC)
	}
	if fWide != 1 {
		t.Fatalf("DROPFILES.fWide = %d, want 1", fWide)
	}

	// Verify UTF-16LE payload + double-NUL termination.
	body := raw[pFiles:]
	if len(body)%2 != 0 {
		t.Fatalf("UTF-16LE body byte length %d is not even", len(body))
	}
	if len(body) < 4 || body[len(body)-4] != 0 || body[len(body)-3] != 0 || body[len(body)-2] != 0 || body[len(body)-1] != 0 {
		t.Fatalf("DROPFILES body missing final double-NUL terminator: last 4 bytes = %v", body[len(body)-4:])
	}

	units := make([]uint16, len(body)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(body[i*2 : i*2+2])
	}

	var decoded []string
	start := 0
	for i, u := range units {
		if u == 0 {
			if i == start {
				// Reached final NUL terminator.
				break
			}
			decoded = append(decoded, string(utf16.Decode(units[start:i])))
			start = i + 1
		}
	}

	if !reflect.DeepEqual(decoded, paths) {
		t.Fatalf("decoded DROPFILES paths = %#v, want %#v", decoded, paths)
	}
}
