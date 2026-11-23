package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestUIDoesNotShadowAPI(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("setup: Content-Type = %q", ct)
	}
	// Unknown API paths stay JSON 404s, also outside v1.
	for _, path := range []string{"/admin/api/v1/nope", "/admin/api/v2/setup", "/admin/api/"} {
		w = e.do(e.admin, "GET", path, nil)
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "not_found")
	}
	// The app itself needs no session and no JSON content type.
	w = e.do(e.admin, "GET", "/admin/libraries", nil)
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("app route: Content-Type = %q", ct)
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("app route: no CSP header")
	}
}

func TestUIGetIgnoresJSONRequirement(t *testing.T) {
	e := newEnv(t)
	for _, ct := range []string{"", "text/html", "application/x-www-form-urlencoded"} {
		w := e.do(e.admin, "GET", "/admin/", nil, withHeader("Content-Type", ct))
		wantStatus(t, w, http.StatusOK)
	}
}

func TestRootRedirects(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/", "/admin"} {
		w := e.do(e.admin, "GET", path, nil)
		wantStatus(t, w, http.StatusPermanentRedirect)
		if loc := w.Header().Get("Location"); loc != "/admin/" {
			t.Fatalf("%s: Location = %q", path, loc)
		}
	}
	// Other unknown paths outside /admin/ are not the UI.
	wantStatus(t, e.do(e.admin, "GET", "/favicon.ico", nil), http.StatusNotFound)
}

func TestUIBehindHostCheck(t *testing.T) {
	e := newEnv(t)
	evil := func(r *http.Request) { r.Host = "evil.example" }
	for _, path := range []string{"/admin/", "/admin/libraries", "/admin/assets/x.js", "/", "/admin"} {
		w := e.do(e.admin, "GET", path, nil, evil)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, "host_not_allowed")
	}
}

// /admin/api without the trailing slash is an API path too, not the app.
func TestUIDoesNotServeAPIRoot(t *testing.T) {
	e := newEnv(t)
	for _, method := range []string{"GET", "HEAD"} {
		w := e.do(e.admin, method, "/admin/api", nil)
		wantStatus(t, w, http.StatusNotFound)
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("%s /admin/api: Content-Type = %q", method, ct)
		}
		if method == "GET" {
			wantError(t, w, "not_found")
		}
	}
}

// A missing file with an extension is a 404, not the app; paths without
// one stay app routes.
func TestUIMissingFilesAreNotFound(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/admin/favicon.ico", "/admin/foo.js", "/admin/libraries/x.css", "/admin/robots.txt"} {
		w := e.do(e.admin, "GET", path, nil)
		wantStatus(t, w, http.StatusNotFound)
		if strings.Contains(strings.ToLower(w.Body.String()), "<!doctype html>") {
			t.Fatalf("%s: answered with the index page", path)
		}
	}
	for _, path := range []string{"/admin/devices", "/admin/setup/tv", "/admin/index.html"} {
		w := e.do(e.admin, "GET", path, nil)
		wantStatus(t, w, http.StatusOK)
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s: Content-Type = %q", path, ct)
		}
	}
}

// Encoded dot segments through the real mux never reach a file outside
// the UI: the mux cleans the path (a redirect to the clean path) or the UI
// refuses it.
func TestUIEncodedTraversal(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{
		"/admin/%2e%2e/%2e%2e/etc/passwd",
		"/admin/%2E%2E/go.mod",
		"/admin/assets/..%2f..%2fgo.mod",
		"/admin/assets/..%2f..",
		"/admin/assets/%2e%2e/index.html",
		"/admin/assets/..%5c..%5cgo.mod",
		"/admin/assets/%252e%252e/index.html",
	} {
		w := e.do(e.admin, "GET", path, nil)
		switch w.Code {
		case http.StatusNotFound:
		case http.StatusMovedPermanently, http.StatusPermanentRedirect:
			loc := w.Header().Get("Location")
			if strings.Contains(loc, "..") || strings.Contains(strings.ToLower(loc), "%2e") {
				t.Errorf("%s: redirect to %q keeps the dot segments", path, loc)
			}
		default:
			t.Errorf("%s: status %d, want 404 or a redirect to the clean path (%s)", path, w.Code, strings.TrimSpace(w.Body.String()))
		}
		if strings.Contains(w.Body.String(), "module ") || strings.Contains(w.Body.String(), "root:") {
			t.Errorf("%s: served a file outside the UI", path)
		}
	}
}
