package clipboard

import (
	"context"
	"encoding/binary"
	"unicode/utf16"
)

// Event represents a local clipboard change detected by the OS clipboard watcher.
type Event struct {
	Text        string
	IsSensitive bool
}

// Engine defines the OS clipboard operations used by flickd.
type Engine interface {
	ReadText() (text string, isSensitive bool, err error)
	WriteText(text string) error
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
