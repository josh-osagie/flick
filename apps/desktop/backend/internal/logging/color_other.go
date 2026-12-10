//go:build !windows

package logging

import (
	"io"
	"os"
)

func enableConsoleColor(w io.Writer) bool {
	if envBool, ok := colorEnvOverride(); ok {
		return envBool
	}

	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
