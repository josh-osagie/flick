package main

import (
	"context"
	"flag"
	"io"
	"net"
	"time"

	"flick/backend/internal/tray"
)

// launchOptions captures how flickd was started.
type launchOptions struct {
	// Background suppresses opening the dashboard on launch (Windows login
	// autostart or an explicit silent start); flickd lives only in the tray.
	Background bool
}

func parseLaunchOptions(args []string) (launchOptions, error) {
	var opts launchOptions
	fs := flag.NewFlagSet("flick", flag.ContinueOnError)
	// Release builds use the GUI subsystem and have no console to print to.
	fs.SetOutput(io.Discard)
	fs.BoolVar(&opts.Background, tray.BackgroundFlag, false, "start silently in the system tray without opening the dashboard")
	if err := fs.Parse(args); err != nil {
		return launchOptions{}, err
	}
	return opts, nil
}

// shouldOpenDashboardOnLaunch opens the browser only for interactive launches
// of release builds. Dev builds (no embedded UI) are started by `pnpm dev`,
// which already serves the Vite UI, so auto-opening would be noise.
func shouldOpenDashboardOnLaunch(opts launchOptions, embeddedUI bool) bool {
	return embeddedUI && !opts.Background
}

// waitForServerReady polls addr until a TCP connection succeeds, ctx is
// canceled, or timeout elapses. Used before opening the browser on launch so
// the first tab never races ahead of the HTTP listener.
func waitForServerReady(ctx context.Context, addr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for {
		if ctx.Err() != nil {
			return false
		}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(25 * time.Millisecond):
		}
	}
}
