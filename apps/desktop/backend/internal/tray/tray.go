package tray

import (
	"log/slog"
	"os"
	"strings"
)

const (
	DefaultTooltip = "Flick — LAN Clipboard & File Sync"
	devUIURL       = "http://localhost:1420"

	// BackgroundFlag is the flickd command-line flag (without dashes) that
	// starts silently in the tray. The Windows autostart entry passes it.
	BackgroundFlag = "background"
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

// ResolveDashboardURL is the single source of truth for where "Open Dashboard"
// points: FLICK_UI_URL if set, else the embedded /dashboard served on uiAddr
// (release builds), else the Vite dev server.
func ResolveDashboardURL(uiAddr string, embeddedUI bool) string {
	if raw := strings.TrimSpace(os.Getenv("FLICK_UI_URL")); raw != "" {
		return raw
	}
	if embeddedUI {
		return "http://" + uiAddr + "/dashboard"
	}
	return devUIURL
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
