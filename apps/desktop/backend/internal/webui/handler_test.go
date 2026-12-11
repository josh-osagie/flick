package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNewSPAHandler(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><body>flick-spa</body></html>"),
		},
		"assets/app-abc123.js": &fstest.MapFile{
			Data: []byte("console.log('flick');"),
		},
		"favicon.svg": &fstest.MapFile{
			Data: []byte("<svg></svg>"),
		},
	}

	h := NewSPAHandler(mockFS)

	t.Run("root redirects to /dashboard", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusFound {
			t.Fatalf("expected 302 for /, got %d", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/dashboard" {
			t.Fatalf("expected redirect to /dashboard, got %q", loc)
		}
	})

	t.Run("SPA route serves index.html with no-cache", func(t *testing.T) {
		for _, path := range []string{"/dashboard", "/dashboard/history"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 for %s, got %d", path, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), "flick-spa") {
				t.Fatalf("expected index.html body for %s, got %q", path, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("expected text/html content-type for %s, got %q", path, ct)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
				t.Fatalf("expected no-cache for %s, got %q", path, cc)
			}
		}
	})

	t.Run("static asset served with immutable cache header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for static asset, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "console.log('flick')") {
			t.Fatalf("unexpected asset body: %q", rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Fatalf("expected immutable Cache-Control for hashed asset, got %q", cc)
		}
	})

	t.Run("unknown /api route returns 404 instead of index.html", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for /api/does-not-exist, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "flick-spa") {
			t.Fatalf("unknown /api route must not serve index.html")
		}
	})

	t.Run("non-GET/HEAD method rejected with 405", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/dashboard", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for POST /dashboard, got %d", rec.Code)
		}
	})
}
