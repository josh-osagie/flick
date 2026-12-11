//go:build windows

package tray

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValueName    = "Flick"
)

func formatAutoStartCommand(exePath string) string {
	cleaned := filepath.Clean(strings.TrimSpace(exePath))
	return `"` + cleaned + `" --` + BackgroundFlag
}

// IsAutoStartEnabled reports whether Flick is registered in HKCU\...\Run.
func IsAutoStartEnabled() bool {
	return isAutoStartEnabledInKey(registry.CURRENT_USER, autoStartRegistryPath, autoStartValueName)
}

// SetAutoStartEnabled adds or removes Flick from HKCU\...\Run using the current
// executable path and the --background flag, so login starts stay silent.
// HKCU needs no administrator privileges.
func SetAutoStartEnabled(enabled bool) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to resolve executable path: %w", err)
	}
	return setAutoStartEnabledInKey(registry.CURRENT_USER, autoStartRegistryPath, autoStartValueName, exePath, enabled)
}

func isAutoStartEnabledInKey(root registry.Key, keyPath, valueName string) bool {
	k, err := registry.OpenKey(root, keyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		return false
	}
	return strings.TrimSpace(val) != ""
}

func setAutoStartEnabledInKey(root registry.Key, keyPath, valueName, exePath string, enabled bool) error {
	if enabled {
		if strings.TrimSpace(exePath) == "" {
			return errors.New("executable path is required")
		}
		k, _, err := registry.CreateKey(root, keyPath, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("failed to open Run registry key: %w", err)
		}
		defer k.Close()

		if err := k.SetStringValue(valueName, formatAutoStartCommand(exePath)); err != nil {
			return fmt.Errorf("failed to write auto-start registry value: %w", err)
		}
		return nil
	}

	k, err := registry.OpenKey(root, keyPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("failed to open Run registry key for removal: %w", err)
	}
	defer k.Close()

	if err := k.DeleteValue(valueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("failed to remove auto-start registry value: %w", err)
	}
	return nil
}
