//go:build windows

package logging

import (
	"io"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func enableConsoleColor(w io.Writer) bool {
	if envBool, ok := colorEnvOverride(); ok {
		return envBool
	}

	if f, ok := w.(*os.File); ok {
		handle := windows.Handle(f.Fd())
		var mode uint32
		if err := windows.GetConsoleMode(handle, &mode); err == nil {
			_ = windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
			return true
		}
	}

	// Support mintty / Git Bash / Windows Terminal when stdio is piped via a wrapper.
	if os.Getenv("WT_SESSION") != "" {
		return true
	}
	term := strings.ToLower(strings.TrimSpace(os.Getenv("TERM")))
	return term != "" && term != "dumb"
}
