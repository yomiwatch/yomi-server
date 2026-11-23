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
