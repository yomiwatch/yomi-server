package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// adminConfirmRoutes: admin changes that need a confirmed password while
// adminConfirmPassword is on (a sample of each kind).
var adminConfirmRoutes = []struct {
	method, path string
	body         any
}{
	{"PUT", "/users/999/admin", map[string]any{"admin": true}},
	{"POST", "/users/999/password-link", nil},
	{"POST", "/invitations", map[string]any{"label": "Gran"}},
	{"POST", "/households", map[string]any{"name": "Other"}},
	{"PUT", "/profiles/999/pin", map[string]any{"pin": "1234"}},
	{"DELETE", "/devices/999", nil},
	{"PUT", "/internet/admin", map[string]any{"enabled": true}},
	{"PUT", "/subtitles/providers", map[string]any{}},
	{"PUT", "/settings", map[string]any{"serverName": "Other"}},
}

func TestAdminConfirmPasswordSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// A fresh sign-in: not confirmed.
	w := e.login("admin", "secret-password", true)
	wantStatus(t, w, http.StatusOK)
	c := cookieFrom(t, w)
	as := func(method, path string, body any) *http.Response {
		e.t.Helper()
		return e.do(e.h, method, "/admin/api/v1"+path, body, withUserCookie(c), withHeader("Content-Type", "application/json")).Result()
	}

	// Off (the default): no confirmation needed.
	if s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)); s.AdminConfirmPassword {
		t.Fatal("adminConfirmPassword is on by default")
	}
	for _, r := range adminConfirmRoutes {
		if res := as(r.method, r.path, r.body); res.StatusCode == http.StatusForbidden {
			t.Errorf("off: %s %s = 403", r.method, r.path)
		}
	}

	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"adminConfirmPassword": true}), http.StatusOK)
	if s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)); !s.AdminConfirmPassword {
		t.Fatal("adminConfirmPassword not stored")
	}
	for _, r := range adminConfirmRoutes {
		wantConfirmationRequired(t, e.do(e.h, r.method, "/admin/api/v1"+r.path, r.body, withUserCookie(c), withHeader("Content-Type", "application/json")))
	}
	// Reading and the library stay open.
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/users", nil, withUserCookie(c)), http.StatusOK)
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/settings", nil, withUserCookie(c)), http.StatusOK)
	// Switching it off is a settings change too.
	wantConfirmationRequired(t, e.do(e.h, "PUT", "/admin/api/v1/settings", map[string]any{"adminConfirmPassword": false}, withUserCookie(c), withHeader("Content-Type", "application/json")))

	// A wrong password does not confirm; the right one does.
	wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/confirm-password", map[string]string{"password": "wrong"}, withUserCookie(c)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/confirm-password", map[string]string{"password": "secret-password"}, withUserCookie(c)), http.StatusNoContent)
	for _, r := range adminConfirmRoutes {
		if res := as(r.method, r.path, r.body); res.StatusCode == http.StatusForbidden {
			t.Errorf("confirmed: %s %s = 403", r.method, r.path)
		}
	}
	// Confirmation lasts 10 minutes.
	e.clock.add(11 * time.Minute)
	wantConfirmationRequired(t, e.do(e.h, "PUT", "/admin/api/v1/settings", map[string]any{"serverName": "Again"}, withUserCookie(c), withHeader("Content-Type", "application/json")))
}
