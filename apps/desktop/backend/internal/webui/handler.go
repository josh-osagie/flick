package webui

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// NewSPAHandler serves a built Vite SPA from distFS.
//
// Behaviour:
//   - GET / redirects 302 to /dashboard so launching flick.exe lands on the live dashboard.
//   - Existing files in distFS are served directly (hashed /assets/* get immutable caching).
//   - Unknown /api/* paths return 404 (never falling back to index.html).
//   - All other GET/HEAD routes fall back to index.html for client-side SPA routing.
func NewSPAHandler(distFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(distFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		cleanPath := path.Clean("/" + r.URL.Path)
		if cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/") {
			http.NotFound(w, r)
			return
		}

		if cleanPath == "/" {
			http.Redirect(w, r, "/dashboard", http.StatusFound)
			return
		}

		relPath := strings.TrimPrefix(cleanPath, "/")
		if relPath != "" && fileExists(distFS, relPath) {
			if strings.HasPrefix(cleanPath, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if cleanPath == "/index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(indexBytes)
		}
	})
}

func fileExists(distFS fs.FS, relPath string) bool {
	info, err := fs.Stat(distFS, relPath)
	return err == nil && !info.IsDir()
}
