//go:build !embedwebui

package webui

import "io/fs"

// DistFS returns nil when flickd is built without -tags embedwebui (dev mode).
func DistFS() fs.FS {
	return nil
}

// HasEmbeddedUI reports whether this binary includes the embedded web UI.
func HasEmbeddedUI() bool {
	return false
}
