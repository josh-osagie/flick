//go:build !windows

package instance

// Acquire is a no-op on non-Windows platforms; flickd always runs.
func Acquire(_ string) (*Lock, error) {
	return &Lock{}, nil
}
