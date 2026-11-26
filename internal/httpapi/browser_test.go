package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// webSelect selects profile p with the user cookie c (and pin, if any).
func (e *env) webSelect(c *http.Cookie, p int64, pin string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(e.tv, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{"pin": pin},
		withCookie(c), withHeader("Content-Type", "application/json"))
}

// Signing out and in again (a new browser device) must not reset the
// wrong-PIN count: it is kept per user for browsers.
func TestBrowserPINFailuresSurviveSignIn(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p)+"/pin", map[string]string{"pin": "1234"}), http.StatusNoContent)
	e.newUser("bram", hh, 0, false)
	c := e.webCookie("bram")
	for i := 0; i < 5; i++ {
		w := e.webSelect(c, p, "0000")
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeWrongPIN)
	}
	wantStatus(t, e.webDo("POST", "/logout", nil, withCookie(c)), http.StatusNoContent)
	c = e.webCookie("bram")
	w := e.webSelect(c, p, "1234")
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeTooManyPINAttempts)
}
