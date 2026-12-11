package tray

import (
	"log/slog"
	"os"
	"strings"
)

const (
	DefaultTooltip = "Flick — LAN Clipboard & File Sync"
	defaultUIURL   = "http://localhost:1420"
)

// Config controls the system tray icon, global hotkey, and dashboard target.
type Config struct {
	Tooltip       string
	UIURL         string
	DisableHotkey bool
	Logger        *slog.Logger
}

// Callbacks wires tray menu actions and global hotkey events back to flickd.
type Callbacks struct {
	OnOpen            func()
	IsPaused          func() bool
	OnTogglePause     func()
	IsAutoStart       func() bool
	OnToggleAutoStart func() error
	OnQuit            func()
}

// DefaultUIURL returns the configured Flick desktop UI URL (FLICK_UI_URL) or
// the default Vite/desktop URL.
func DefaultUIURL() string {
	if raw := strings.TrimSpace(os.Getenv("FLICK_UI_URL")); raw != "" {
		return raw
	}
	return defaultUIURL
}

func (c Config) effectiveTooltip() string {
	if trimmed := strings.TrimSpace(c.Tooltip); trimmed != "" {
		return trimmed
	}
	return DefaultTooltip
}

func (c Config) effectiveLogger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger.With("component", "tray")
	}
	return slog.Default().With("component", "tray")
}
