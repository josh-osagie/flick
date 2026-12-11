package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUIHandlerEmbeddedWebUIAndAPIPrecedence(t *testing.T) {
	state, err := NewAppState("127.0.0.1", 41731, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.WebUI = fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><body>embedded-flick-ui</body></html>"),
		},
		"assets/main-xyz.js": &fstest.MapFile{
			Data: []byte("window.__FLICK__ = true;"),
		},
	}

	srv := httptest.NewServer(state.UIHandler())
	defer srv.Close()

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	t.Run("GET / redirects to /dashboard", func(t *testing.T) {
		resp, err := client.Get(srv.URL + "/")
		if err != nil {
			t.Fatalf("GET / failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("expected 302, got %d", resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/dashboard" {
			t.Fatalf("expected Location /dashboard, got %q", loc)
		}
	})

	t.Run("GET /dashboard serves embedded SPA HTML", func(t *testing.T) {
		resp, err := client.Get(srv.URL + "/dashboard")
		if err != nil {
			t.Fatalf("GET /dashboard failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		if !strings.Contains(string(body), "embedded-flick-ui") {
			t.Fatalf("expected embedded SPA HTML, got %q", string(body))
		}
	})

	t.Run("GET /assets/main-xyz.js serves static asset", func(t *testing.T) {
		resp, err := client.Get(srv.URL + "/assets/main-xyz.js")
		if err != nil {
			t.Fatalf("GET asset failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "window.__FLICK__") {
			t.Fatalf("unexpected asset response: status=%d body=%q", resp.StatusCode, string(body))
		}
	})

	t.Run("GET /api/snapshot takes precedence over SPA handler", func(t *testing.T) {
		resp, err := client.Get(srv.URL + "/api/snapshot")
		if err != nil {
			t.Fatalf("GET /api/snapshot failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var payload map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			t.Fatalf("expected valid JSON from /api/snapshot, got err: %v", err)
		}
		if _, ok := payload["connection"]; !ok {
			t.Fatalf("expected connection field in snapshot JSON")
		}
	})

	t.Run("same-origin POST /api/pause succeeds with loopback Origin header", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/pause", strings.NewReader(`{"paused":true}`))
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /api/pause failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200/204 for same-origin POST /api/pause, got %d", resp.StatusCode)
		}
	})

	t.Run("foreign Origin on POST /api/pause is rejected with 403", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/pause", strings.NewReader(`{"paused":false}`))
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://evil.example")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /api/pause failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for foreign origin, got %d", resp.StatusCode)
		}
	})

	t.Run("allowlisted dev origin http://localhost:1420 succeeds even with Sec-Fetch-Site: cross-site", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/pairing-qr", nil)
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Flick-Client", "1")
		req.Header.Set("Origin", "http://localhost:1420")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /api/pairing-qr failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for allowlisted localhost:1420 with Sec-Fetch-Site: cross-site, got %d", resp.StatusCode)
		}
	})

	t.Run("cross-site request without allowlisted origin is still blocked with 403", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/pairing-qr", nil)
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Flick-Client", "1")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /api/pairing-qr failed: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for cross-site request without allowlisted origin, got %d", resp.StatusCode)
		}
	})

	t.Run("unknown /api route returns 404, not index.html", func(t *testing.T) {
		resp, err := client.Get(srv.URL + "/api/nonexistent")
		if err != nil {
			t.Fatalf("GET /api/nonexistent failed: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", resp.StatusCode)
		}
		if strings.Contains(string(body), "embedded-flick-ui") {
			t.Fatalf("unknown /api route must not return SPA HTML")
		}
	})
}
