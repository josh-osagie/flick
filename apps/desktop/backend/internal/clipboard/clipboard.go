package clipboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math/bits"
	"unicode/utf16"
)

// Event represents a local clipboard change detected by the OS clipboard watcher.
type Event struct {
	Text        string
	ImagePNG    []byte
	IsSensitive bool
}

// Engine defines the OS clipboard operations used by flickd.
type Engine interface {
	ReadText() (text string, isSensitive bool, err error)
	ReadImage() (pngBytes []byte, isSensitive bool, err error)
	WriteText(text string) error
	WriteImage(pngBytes []byte) error
	WriteFiles(paths []string) error
	Watch(ctx context.Context, onChange func(Event)) error
}

// EncodeUTF16NullTerminated encodes a Go UTF-8 string into a NUL-terminated UTF-16 slice
// suitable for Windows CF_UNICODETEXT clipboard memory.
func EncodeUTF16NullTerminated(s string) []uint16 {
	encoded := utf16.Encode([]rune(s))
	return append(encoded, 0)
}

// DecodeUTF16NullTerminated decodes a UTF-16 buffer up to the first NUL terminator (0x0000).
func DecodeUTF16NullTerminated(buf []uint16) string {
	end := len(buf)
	for i, v := range buf {
		if v == 0 {
			end = i
			break
		}
	}
	return string(utf16.Decode(buf[:end]))
}

const dropFilesHeaderSize = 20

// EncodeDropFiles constructs a Win32 DROPFILES binary payload (for CF_HDROP)
// with pFiles=20, pt={0,0}, fNC=0, fWide=1, followed by NUL-terminated UTF-16LE
// file paths and a final terminating NUL (double-NUL termination).
func EncodeDropFiles(paths []string) []byte {
	// Pre-calculate exact capacity: 20-byte header + UTF-16LE paths with NUL + final NUL.
	totalBytes := dropFilesHeaderSize + 2
	encodedPaths := make([][]uint16, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		u16 := utf16.Encode([]rune(p))
		encodedPaths = append(encodedPaths, u16)
		totalBytes += (len(u16) + 1) * 2
	}

	buf := make([]byte, dropFilesHeaderSize, totalBytes)
	// DWORD pFiles = 20
	binary.LittleEndian.PutUint32(buf[0:4], dropFilesHeaderSize)
	// POINT pt = {0, 0} (bytes 4..11 already zero)
	// BOOL fNC = 0 (bytes 12..15 already zero)
	// BOOL fWide = 1
	binary.LittleEndian.PutUint32(buf[16:20], 1)

	for _, u16 := range encodedPaths {
		for _, unit := range u16 {
			buf = binary.LittleEndian.AppendUint16(buf, unit)
		}
		buf = append(buf, 0, 0)
	}
	// Final NUL terminator completing the double-NUL-terminated list.
	buf = append(buf, 0, 0)
	return buf
}

const (
	bitmapInfoHeaderSize = 40
	dibCompressionRGB    = 0
	dibCompressionFields = 3
	maxDIBDimension      = 16384
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// EncodeImageAsPNG validates and normalizes an encoded image (PNG or JPEG) into PNG bytes.
// If the input is already a valid PNG, a copy of the original bytes is returned without re-encoding.
func EncodeImageAsPNG(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("image data is empty")
	}
	if bytes.HasPrefix(raw, pngSignature) {
		if _, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil {
			out := make([]byte, len(raw))
			copy(out, raw)
			return out, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image: %w", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("failed to encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// EncodePNGToDIB decodes a PNG (or JPEG) byte slice and encodes it as a standard
// 32-bit BI_RGB Win32 CF_DIB (40-byte BITMAPINFOHEADER + bottom-up BGRA pixels).
func EncodePNGToDIB(imgBytes []byte) ([]byte, error) {
	if len(imgBytes) == 0 {
		return nil, errors.New("image data is empty")
	}
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image for DIB: %w", err)
	}

	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w <= 0 || h <= 0 || w > maxDIBDimension || h > maxDIBDimension {
		return nil, fmt.Errorf("invalid image dimensions %dx%d", w, h)
	}

	pixelBytes := w * h * 4
	dib := make([]byte, bitmapInfoHeaderSize+pixelBytes)

	// BITMAPINFOHEADER (40 bytes, little-endian)
	binary.LittleEndian.PutUint32(dib[0:4], bitmapInfoHeaderSize)  // biSize
	binary.LittleEndian.PutUint32(dib[4:8], uint32(int32(w)))      // biWidth
	binary.LittleEndian.PutUint32(dib[8:12], uint32(int32(h)))     // biHeight (positive = bottom-up)
	binary.LittleEndian.PutUint16(dib[12:14], 1)                   // biPlanes
	binary.LittleEndian.PutUint16(dib[14:16], 32)                  // biBitCount
	binary.LittleEndian.PutUint32(dib[16:20], dibCompressionRGB)   // biCompression = BI_RGB
	binary.LittleEndian.PutUint32(dib[20:24], uint32(pixelBytes))  // biSizeImage

	// Write bottom-up BGRA rows
	dstOffset := bitmapInfoHeaderSize
	for row := h - 1; row >= 0; row-- {
		sy := bounds.Min.Y + row
		for col := 0; col < w; col++ {
			sx := bounds.Min.X + col
			c := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
			dib[dstOffset+0] = c.B
			dib[dstOffset+1] = c.G
			dib[dstOffset+2] = c.R
			dib[dstOffset+3] = c.A
			dstOffset += 4
		}
	}

	return dib, nil
}

// DecodeDIBToPNG converts a Win32 CF_DIB / CF_DIBV5 payload (24-bit or 32-bit
// BI_RGB / BI_BITFIELDS) into a standard PNG byte slice.
func DecodeDIBToPNG(dib []byte) ([]byte, error) {
	if len(dib) < bitmapInfoHeaderSize {
		return nil, errors.New("DIB payload shorter than BITMAPINFOHEADER")
	}

	headerSize := binary.LittleEndian.Uint32(dib[0:4])
	if headerSize < bitmapInfoHeaderSize || int(headerSize) > len(dib) {
		return nil, fmt.Errorf("invalid DIB header size %d", headerSize)
	}

	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	rawH := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	topDown := rawH < 0
	h := rawH
	if h < 0 {
		h = -h
	}
	if w <= 0 || h <= 0 || w > maxDIBDimension || h > maxDIBDimension {
		return nil, fmt.Errorf("invalid DIB dimensions %dx%d", w, h)
	}

	bitCount := binary.LittleEndian.Uint16(dib[14:16])
	if bitCount != 24 && bitCount != 32 {
		return nil, fmt.Errorf("unsupported DIB bit depth %d (only 24 and 32 supported)", bitCount)
	}

	compression := binary.LittleEndian.Uint32(dib[16:20])
	if compression != dibCompressionRGB && compression != dibCompressionFields {
		return nil, fmt.Errorf("unsupported DIB compression %d", compression)
	}
	if compression == dibCompressionFields && bitCount != 32 {
		return nil, fmt.Errorf("unsupported BI_BITFIELDS bit depth %d", bitCount)
	}

	offset := int(headerSize)
	var rMask, gMask, bMask, aMask uint32
	if compression == dibCompressionFields {
		if headerSize == bitmapInfoHeaderSize {
			if len(dib) < offset+12 {
				return nil, errors.New("truncated DIB bitfield masks")
			}
			rMask = binary.LittleEndian.Uint32(dib[offset : offset+4])
			gMask = binary.LittleEndian.Uint32(dib[offset+4 : offset+8])
			bMask = binary.LittleEndian.Uint32(dib[offset+8 : offset+12])
			offset += 12
		} else if headerSize >= 52 {
			rMask = binary.LittleEndian.Uint32(dib[40:44])
			gMask = binary.LittleEndian.Uint32(dib[44:48])
			bMask = binary.LittleEndian.Uint32(dib[48:52])
			if headerSize >= 56 {
				aMask = binary.LittleEndian.Uint32(dib[52:56])
			}
		}
	}

	stride := ((w*int(bitCount) + 31) / 32) * 4
	needed := offset + stride*h
	if needed > len(dib) {
		return nil, fmt.Errorf("truncated DIB pixel data: need %d bytes, have %d", needed, len(dib))
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	hasNonZeroAlpha := false

	for y := 0; y < h; y++ {
		srcRow := y
		if !topDown {
			srcRow = h - 1 - y
		}
		rowStart := offset + srcRow*stride
		dstRowStart := y * img.Stride

		if bitCount == 24 {
			hasNonZeroAlpha = true
			for x := 0; x < w; x++ {
				p := rowStart + x*3
				d := dstRowStart + x*4
				img.Pix[d+0] = dib[p+2] // R
				img.Pix[d+1] = dib[p+1] // G
				img.Pix[d+2] = dib[p+0] // B
				img.Pix[d+3] = 255      // A
			}
		} else if compression == dibCompressionRGB {
			for x := 0; x < w; x++ {
				p := rowStart + x*4
				d := dstRowStart + x*4
				a := dib[p+3]
				if a != 0 {
					hasNonZeroAlpha = true
				}
				img.Pix[d+0] = dib[p+2] // R
				img.Pix[d+1] = dib[p+1] // G
				img.Pix[d+2] = dib[p+0] // B
				img.Pix[d+3] = a        // A
			}
		} else {
			for x := 0; x < w; x++ {
				p := rowStart + x*4
				pixel := binary.LittleEndian.Uint32(dib[p : p+4])
				d := dstRowStart + x*4
				img.Pix[d+0] = extractMaskedChannel(pixel, rMask)
				img.Pix[d+1] = extractMaskedChannel(pixel, gMask)
				img.Pix[d+2] = extractMaskedChannel(pixel, bMask)
				if aMask != 0 {
					a := extractMaskedChannel(pixel, aMask)
					if a != 0 {
						hasNonZeroAlpha = true
					}
					img.Pix[d+3] = a
				} else {
					hasNonZeroAlpha = true
					img.Pix[d+3] = 255
				}
			}
		}
	}

	// Many Windows GDI screenshots write alpha=0 for all pixels in 32-bit BI_RGB DIBs.
	// Treat an all-zero alpha channel as fully opaque.
	if !hasNonZeroAlpha {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("failed to encode DIB as PNG: %w", err)
	}
	return buf.Bytes(), nil
}

func extractMaskedChannel(pixel, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	width := bits.OnesCount32(mask)
	val := (pixel & mask) >> shift
	if width == 8 {
		return uint8(val)
	}
	maxVal := uint32((1 << width) - 1)
	if maxVal == 0 {
		return 0
	}
	return uint8((val * 255) / maxVal)
}
