//go:build !windows

package tray

// IsAutoStartEnabled is a no-op stub on non-Windows platforms.
func IsAutoStartEnabled() bool {
	return false
}

// SetAutoStartEnabled is a no-op stub on non-Windows platforms.
func SetAutoStartEnabled(_ bool) error {
	return nil
}
