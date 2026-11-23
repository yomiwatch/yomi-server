package adminui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const wantCSP = "default-src 'self'; img-src 'self' data: https://image.tmdb.org; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// testFS stands in for a real build: the committed dist only has the
// placeholder index.html, without assets.
var testFS = fstest.MapFS{
	"index.html":            {Data: []byte("<!doctype html><title>Yomi</title>")},
	"assets/index-abc1.js":  {Data: []byte("console.log(1)")},
	"assets/index-abc1.css": {Data: []byte("body{}")},
	"favicon.svg":           {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
	".secret.txt":           {Data: []byte("do not serve")},
	".env":                  {Data: []byte("KEY=1")},
}

func get(h http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func wantSecurityHeaders(t *testing.T, path string, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("%s: CSP = %q", path, got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("%s: X-Content-Type-Options = %q", path, got)
	}
	// TMDB posters are loaded cross-origin: the LAN address must not leak.
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("%s: Referrer-Policy = %q", path, got)
	}
}

func TestUIServesIndexForAppRoutes(t *testing.T) {
	for name, h := range map[string]http.Handler{"embedded": Handler(), "built": newHandler(testFS)} {
		for _, path := range []string{"/admin/", "/admin/libraries", "/admin/profiles/3"} {
			w := get(h, "GET", path)
			if w.Code != http.StatusOK {
				t.Fatalf("%s %s: status %d", name, path, w.Code)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("%s %s: Content-Type = %q", name, path, ct)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
				t.Errorf("%s %s: Cache-Control = %q", name, path, cc)
			}
			if !strings.Contains(strings.ToLower(w.Body.String()), "<!doctype html>") {
				t.Errorf("%s %s: body is not the index page: %q", name, path, w.Body.String())
			}
			wantSecurityHeaders(t, path, w)
		}
	}
	// HEAD answers like GET, without a body.
	w := get(newHandler(testFS), "HEAD", "/admin/libraries")
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("HEAD: status %d, body %q", w.Code, w.Body.String())
	}
	// The UI only reads.
	w = get(newHandler(testFS), "POST", "/admin/libraries")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status %d, want 405", w.Code)
	}
	wantSecurityHeaders(t, "POST", w)
}

func TestUIAssetsCached(t *testing.T) {
	h := newHandler(testFS)
	for path, ctype := range map[string]string{
		"/admin/assets/index-abc1.js":  "text/javascript",
		"/admin/assets/index-abc1.css": "text/css",
	} {
		w := get(h, "GET", path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, w.Code)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("%s: Cache-Control = %q", path, cc)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, ctype) {
			t.Errorf("%s: Content-Type = %q", path, ct)
		}
		wantSecurityHeaders(t, path, w)
	}
	for _, path := range []string{"/admin/assets/missing.js", "/admin/assets/", "/admin/assets/../index.html", "/admin/assets/sub/../../index.html"} {
		w := get(h, "GET", path)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, w.Code)
		}
		if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
			t.Errorf("%s: a missing asset must not be cached as immutable", path)
		}
		wantSecurityHeaders(t, path, w)
	}
}

func TestUIFilesWithExtension(t *testing.T) {
	h := newHandler(testFS)
	// A file at the top of dist is served, revalidated like the index.
	w := get(h, "GET", "/admin/favicon.svg")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("favicon.svg: status %d, Content-Type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("favicon.svg: Cache-Control = %q", cc)
	}
	// Missing files and files below the top are 404s, not the index page.
	for _, path := range []string{"/admin/favicon.ico", "/admin/foo.js", "/admin/profiles/favicon.svg", "/admin/../index.html", "/admin/a/../favicon.svg", "/admin/../../etc/passwd", "/admin/x//y"} {
		w := get(h, "GET", path)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, w.Code)
		}
		wantSecurityHeaders(t, path, w)
	}
	// Names starting with a dot are never served, even when they exist.
	for _, path := range []string{"/admin/.secret.txt", "/admin/.env", "/admin/.missing"} {
		w := get(h, "GET", path)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "do not serve") || strings.Contains(w.Body.String(), "KEY=") {
			t.Errorf("%s: served a dot file", path)
		}
	}
	// Trailing slashes on app routes are fine.
	if w := get(h, "GET", "/admin/libraries/"); w.Code != http.StatusOK {
		t.Errorf("/admin/libraries/: status %d", w.Code)
	}
}
