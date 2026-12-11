//go:build windows

package instance

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// Acquire opens or creates the named mutex. A pre-existing mutex means
// another flickd in this session owns it.
func Acquire(name string) (*Lock, error) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("invalid instance lock name: %w", err)
	}

	handle, err := windows.CreateMutex(nil, false, namePtr)
	if handle == 0 {
		return nil, fmt.Errorf("CreateMutex %q failed: %w", name, err)
	}

	return &Lock{
		alreadyRunning: errors.Is(err, windows.ERROR_ALREADY_EXISTS),
		release:        func() { _ = windows.CloseHandle(handle) },
	}, nil
}
