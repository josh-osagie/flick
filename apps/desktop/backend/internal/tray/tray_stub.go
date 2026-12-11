//go:build !windows

package tray

import "context"

// OpenDashboard is a no-op stub on non-Windows platforms.
func OpenDashboard(_ string) error {
	return nil
}

// Run blocks until ctx is canceled on non-Windows platforms.
func Run(ctx context.Context, _ Config, _ Callbacks) error {
	<-ctx.Done()
	return nil
}
