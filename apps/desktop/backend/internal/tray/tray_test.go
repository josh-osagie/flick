package tray

import (
	"context"
	"testing"
	"time"
)

func TestResolveDashboardURL(t *testing.T) {
	const uiAddr = "127.0.0.1:41732"
	tests := []struct {
		name     string
		env      string
		embedded bool
		want     string
	}{
		{name: "dev build falls back to Vite", embedded: false, want: "http://localhost:1420"},
		{name: "release build serves embedded dashboard", embedded: true, want: "http://127.0.0.1:41732/dashboard"},
		{name: "env override wins over embedded", env: "http://127.0.0.1:5173/dashboard", embedded: true, want: "http://127.0.0.1:5173/dashboard"},
		{name: "env override wins in dev", env: " http://127.0.0.1:5173/ ", embedded: false, want: "http://127.0.0.1:5173/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FLICK_UI_URL", tc.env)
			if got := ResolveDashboardURL(uiAddr, tc.embedded); got != tc.want {
				t.Fatalf("ResolveDashboardURL() = %q, want %q", got, tc.want)
			}
		})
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
