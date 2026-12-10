package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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

func TestPNGToDIBRoundTrip(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	src.SetNRGBA(2, 0, color.NRGBA{R: 0, G: 0, B: 255, A: 200})
	src.SetNRGBA(0, 1, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
	src.SetNRGBA(1, 1, color.NRGBA{R: 200, G: 150, B: 100, A: 128})
	src.SetNRGBA(2, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}

	dib, err := EncodePNGToDIB(pngBuf.Bytes())
	if err != nil {
		t.Fatalf("EncodePNGToDIB failed: %v", err)
	}

	// Verify 40-byte BITMAPINFOHEADER layout.
	if len(dib) != 40+3*2*4 {
		t.Fatalf("unexpected DIB byte length: got %d, want %d", len(dib), 40+3*2*4)
	}
	if biSize := binary.LittleEndian.Uint32(dib[0:4]); biSize != 40 {
		t.Fatalf("biSize = %d, want 40", biSize)
	}
	if biWidth := int32(binary.LittleEndian.Uint32(dib[4:8])); biWidth != 3 {
		t.Fatalf("biWidth = %d, want 3", biWidth)
	}
	if biHeight := int32(binary.LittleEndian.Uint32(dib[8:12])); biHeight != 2 {
		t.Fatalf("biHeight = %d, want 2", biHeight)
	}
	if biPlanes := binary.LittleEndian.Uint16(dib[12:14]); biPlanes != 1 {
		t.Fatalf("biPlanes = %d, want 1", biPlanes)
	}
	if biBitCount := binary.LittleEndian.Uint16(dib[14:16]); biBitCount != 32 {
		t.Fatalf("biBitCount = %d, want 32", biBitCount)
	}
	if biCompression := binary.LittleEndian.Uint32(dib[16:20]); biCompression != 0 {
		t.Fatalf("biCompression = %d, want 0 (BI_RGB)", biCompression)
	}

	roundTrippedPNG, err := DecodeDIBToPNG(dib)
	if err != nil {
		t.Fatalf("DecodeDIBToPNG failed: %v", err)
	}

	decodedImg, err := png.Decode(bytes.NewReader(roundTrippedPNG))
	if err != nil {
		t.Fatalf("png.Decode round-tripped image failed: %v", err)
	}
	if decodedImg.Bounds() != src.Bounds() {
		t.Fatalf("bounds mismatch: got %v, want %v", decodedImg.Bounds(), src.Bounds())
	}

	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			got := color.NRGBAModel.Convert(decodedImg.At(x, y)).(color.NRGBA)
			want := src.NRGBAAt(x, y)
			if got != want {
				t.Fatalf("pixel (%d,%d) mismatch: got %+v, want %+v", x, y, got, want)
			}
		}
	}
}

func TestDecodeDIB24BitAndZeroAlpha32Bit(t *testing.T) {
	// 1. 24-bit bottom-up DIB (width=1, height=1, stride=4 with 1-byte row padding).
	dib24 := make([]byte, 40+4)
	binary.LittleEndian.PutUint32(dib24[0:4], 40)
	binary.LittleEndian.PutUint32(dib24[4:8], 1)
	binary.LittleEndian.PutUint32(dib24[8:12], 1)
	binary.LittleEndian.PutUint16(dib24[12:14], 1)
	binary.LittleEndian.PutUint16(dib24[14:16], 24)
	// BGR = (0x33, 0x22, 0x11)
	dib24[40] = 0x33
	dib24[41] = 0x22
	dib24[42] = 0x11

	png24, err := DecodeDIBToPNG(dib24)
	if err != nil {
		t.Fatalf("DecodeDIBToPNG(24-bit) failed: %v", err)
	}
	img24, err := png.Decode(bytes.NewReader(png24))
	if err != nil {
		t.Fatalf("png.Decode(24-bit) failed: %v", err)
	}
	got24 := color.NRGBAModel.Convert(img24.At(0, 0)).(color.NRGBA)
	want24 := color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}
	if got24 != want24 {
		t.Fatalf("24-bit pixel mismatch: got %+v, want %+v", got24, want24)
	}

	// 2. 32-bit BI_RGB DIB with GDI all-zero alpha MUST become opaque (A=255).
	dib32 := make([]byte, 40+4)
	binary.LittleEndian.PutUint32(dib32[0:4], 40)
	binary.LittleEndian.PutUint32(dib32[4:8], 1)
	binary.LittleEndian.PutUint32(dib32[8:12], 1)
	binary.LittleEndian.PutUint16(dib32[12:14], 1)
	binary.LittleEndian.PutUint16(dib32[14:16], 32)
	dib32[40] = 0xAA // B
	dib32[41] = 0xBB // G
	dib32[42] = 0xCC // R
	dib32[43] = 0x00 // A = 0 (GDI opaque)

	png32, err := DecodeDIBToPNG(dib32)
	if err != nil {
		t.Fatalf("DecodeDIBToPNG(32-bit zero alpha) failed: %v", err)
	}
	img32, err := png.Decode(bytes.NewReader(png32))
	if err != nil {
		t.Fatalf("png.Decode(32-bit) failed: %v", err)
	}
	got32 := color.NRGBAModel.Convert(img32.At(0, 0)).(color.NRGBA)
	want32 := color.NRGBA{R: 0xCC, G: 0xBB, B: 0xAA, A: 255}
	if got32 != want32 {
		t.Fatalf("32-bit zero-alpha pixel mismatch: got %+v, want %+v", got32, want32)
	}
}

func TestEncodeImageAsPNGFromJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, color.RGBA{R: 120, G: 80, B: 200, A: 255})
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode failed: %v", err)
	}

	pngBytes, err := EncodeImageAsPNG(jpgBuf.Bytes())
	if err != nil {
		t.Fatalf("EncodeImageAsPNG(jpeg) failed: %v", err)
	}
	if !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("expected PNG header after converting JPEG")
	}
}
