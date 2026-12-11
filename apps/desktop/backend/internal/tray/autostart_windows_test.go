//go:build windows

package tray

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestFormatAutoStartCommand(t *testing.T) {
	got := formatAutoStartCommand(`C:\Program Files\Flick\flickd.exe`)
	want := `"C:\Program Files\Flick\flickd.exe" --background`
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestAutoStartRegistryRoundTrip(t *testing.T) {
	testKeyPath := fmt.Sprintf(`Software\FlickTestAutoStart_%d`, time.Now().UnixNano())
	defer func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, testKeyPath)
	}()

	if isAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest") {
		t.Fatalf("expected auto-start to be false before enabling")
	}

	exe := `C:\Users\Test User\AppData\Local\Flick\flickd.exe`
	if err := setAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest", exe, true); err != nil {
		t.Fatalf("enable auto-start failed: %v", err)
	}
	if !isAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest") {
		t.Fatalf("expected auto-start to be true after enabling")
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, testKeyPath, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("open test key failed: %v", err)
	}
	val, _, err := k.GetStringValue("FlickTest")
	k.Close()
	if err != nil {
		t.Fatalf("read test value failed: %v", err)
	}
	if want := `"` + exe + `" --background`; val != want {
		t.Fatalf("expected autostart command %q, got %q", want, val)
	}

	if err := setAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest", exe, false); err != nil {
		t.Fatalf("disable auto-start failed: %v", err)
	}
	if isAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest") {
		t.Fatalf("expected auto-start to be false after disabling")
	}

	// Disabling again when already absent should be a clean no-op.
	if err := setAutoStartEnabledInKey(registry.CURRENT_USER, testKeyPath, "FlickTest", exe, false); err != nil {
		t.Fatalf("idempotent disable failed: %v", err)
	}
}
