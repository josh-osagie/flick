//go:build embedwebui

package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

// DistFS returns the embedded desktop web UI filesystem when compiled with -tags embedwebui.
func DistFS() fs.FS {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return nil
	}
	return sub
}

// HasEmbeddedUI reports whether this binary includes the embedded web UI.
func HasEmbeddedUI() bool {
	return DistFS() != nil
}
