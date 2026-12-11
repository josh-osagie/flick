package tray

import (
	"context"
	"testing"
	"time"
)

func TestDefaultUIURL(t *testing.T) {
	t.Setenv("FLICK_UI_URL", "")
	if got := DefaultUIURL(); got != "http://localhost:1420" {
		t.Fatalf("expected default UI URL http://localhost:1420, got %q", got)
	}

	t.Setenv("FLICK_UI_URL", "http://127.0.0.1:5173/dashboard")
	if got := DefaultUIURL(); got != "http://127.0.0.1:5173/dashboard" {
		t.Fatalf("expected overridden UI URL, got %q", got)
	}
}

func TestConfigEffectiveTooltip(t *testing.T) {
	if got := (Config{}).effectiveTooltip(); got != DefaultTooltip {
		t.Fatalf("expected default tooltip %q, got %q", DefaultTooltip, got)
	}
	if got := (Config{Tooltip: "Custom"}).effectiveTooltip(); got != "Custom" {
		t.Fatalf("expected custom tooltip, got %q", got)
	}
}

func TestRunStartsAndStopsCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Config{DisableHotkey: true}, Callbacks{
			OnOpen:            func() {},
			IsPaused:          func() bool { return false },
			OnTogglePause:     func() {},
			IsAutoStart:       func() bool { return false },
			OnToggleAutoStart: func() error { return nil },
			OnQuit:            cancel,
		})
	}()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("tray.Run returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for tray.Run to exit after context cancellation")
	}
}
