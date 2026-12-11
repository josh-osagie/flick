//go:build !windows

package transport

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

func defaultOpenFile(path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("open", absPath).Start()
	}
	return exec.Command("xdg-open", absPath).Start()
}
