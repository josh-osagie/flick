//go:build windows

package clipboard

import (
	"context"
	"testing"
	"time"
)

func TestWindowsSensitiveFormatRegistration(t *testing.T) {
	exclude1, canInclude1 := RegisterSensitiveFormats()
	if exclude1 == 0 {
		t.Fatalf("expected non-zero format ID for ExcludeClipboardContentFromMonitorProcessing")
	}
	if canInclude1 == 0 {
		t.Fatalf("expected non-zero format ID for CanIncludeInClipboardHistory")
	}
	if exclude1 == canInclude1 {
		t.Fatalf("expected distinct format IDs, both were %d", exclude1)
	}
	if exclude1 < 0xC000 || exclude1 > 0xFFFF {
		t.Fatalf("exclude format ID 0x%X outside Win32 registered range 0xC000..0xFFFF", exclude1)
	}
	if canInclude1 < 0xC000 || canInclude1 > 0xFFFF {
		t.Fatalf("canInclude format ID 0x%X outside Win32 registered range 0xC000..0xFFFF", canInclude1)
	}

	// Idempotent across calls.
	exclude2, canInclude2 := RegisterSensitiveFormats()
	if exclude1 != exclude2 || canInclude1 != canInclude2 {
		t.Fatalf("RegisterSensitiveFormats not idempotent: (%d,%d) vs (%d,%d)", exclude1, canInclude1, exclude2, canInclude2)
	}
}

func TestWindowsPNGFormatRegistration(t *testing.T) {
	pngFmt1 := RegisterPNGFormat()
	if pngFmt1 == 0 {
		t.Fatalf("expected non-zero format ID for PNG")
	}
	if pngFmt1 < 0xC000 || pngFmt1 > 0xFFFF {
		t.Fatalf("PNG format ID 0x%X outside Win32 registered range 0xC000..0xFFFF", pngFmt1)
	}
	if pngFmt2 := RegisterPNGFormat(); pngFmt1 != pngFmt2 {
		t.Fatalf("RegisterPNGFormat not idempotent: %d vs %d", pngFmt1, pngFmt2)
	}
}

func TestWindowsWatchLifecycle(t *testing.T) {
	engine := New()
	ctx, cancel := context.WithCancel(context.Background())

	watchDone := make(chan error, 1)
	go func() {
		watchDone <- engine.Watch(ctx, func(_ Event) {})
	}()

	// Give the message-only HWND_MESSAGE window a moment to register AddClipboardFormatListener.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-watchDone:
		if err != nil {
			t.Fatalf("Watch returned error on clean cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Watch did not exit promptly after context cancel")
	}
}
