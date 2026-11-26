package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

func (e *env) confirmPassword(c *http.Cookie, password string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.webDo("POST", "/me/confirm-password", map[string]string{"password": password}, withCookie(c))
}

// confirmedCookie signs username in and confirms the password, so the
// session may change the household for the next 10 minutes.
func (e *env) confirmedCookie(username string) *http.Cookie {
	e.t.Helper()
	c := e.webCookie(username)
	wantStatus(e.t, e.confirmPassword(c, userPassword), http.StatusNoContent)
	return c
}

func wantConfirmationRequired(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodePasswordConfirmationRequired)
}

type confirmRoute struct {
	method, path string
	body         any
	status       int // after confirming
}

// confirmRoutes: every route that needs a confirmed password, with the
// status it gives once confirmed. Each works on its own fixture state.
func confirmRoutes(e *env, f *hhFixture) []confirmRoute {
	tv := e.tvIn("Living room", f.a)
	tv2 := e.tvIn("Bedroom", f.a)
	inv := e.adminInvite("For Ann", f.a)
	inv2 := e.adminInvite("For Bob", f.a)
	umaBrowser := e.browserDevices(f.uma.ID)
	if len(umaBrowser) == 0 {
		e.webCookie("uma")
		umaBrowser = e.browserDevices(f.uma.ID)
	}
	pb := e.profileIn("Second kid", f.a)
	pc := e.profileIn("Third kid", f.a)
	return []confirmRoute{
		// First: changing uma's profile below also ends her browsers.
		{"DELETE", "/devices/" + itoa(umaBrowser[0].id), nil, http.StatusNoContent},
		{"POST", "/household/profiles", map[string]any{"name": "New"}, http.StatusCreated},
		{"PUT", "/household/profiles/" + itoa(f.pa), map[string]any{"maxAge": nil}, http.StatusNoContent},
		{"PUT", "/household/profiles/" + itoa(f.pa) + "/pin", map[string]any{"pin": "1234"}, http.StatusNoContent},
		{"DELETE", "/household/profiles/" + itoa(f.pa) + "/pin", nil, http.StatusNoContent},
		{"PUT", "/household/users/" + itoa(f.uma.ID), map[string]any{"profileId": pb}, http.StatusOK},
		{"POST", "/household/users/" + itoa(f.pia.ID) + "/password-link", nil, http.StatusOK},
		{"DELETE", "/household/users/" + itoa(f.pia.ID) + "/sessions", nil, http.StatusNoContent},
		{"POST", "/household/invitations", map[string]any{"label": "Gran", "profileId": nil}, http.StatusCreated},
		{"POST", "/household/invitations/" + itoa(inv) + "/reissue", nil, http.StatusOK},
		{"DELETE", "/household/invitations/" + itoa(inv2), nil, http.StatusNoContent},
		{"PUT", "/devices/" + itoa(tv), map[string]any{"lockedProfileId": pc}, http.StatusNoContent},
		{"DELETE", "/devices/" + itoa(tv2), nil, http.StatusNoContent},
		{"DELETE", "/household/users/" + itoa(f.pia.ID), nil, http.StatusNoContent},
		{"DELETE", "/household/profiles/" + itoa(pc), nil, http.StatusNoContent},
	}
}

func TestChangesNeedConfirmedPassword(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	e := f.e
	c := e.webCookie("mia")
	routes := confirmRoutes(e, f)
	for _, r := range routes {
		wantConfirmationRequired(t, e.webDo(r.method, r.path, r.body, withCookie(c)))
	}
	// Reading stays open.
	wantStatus(t, e.webDo("GET", "/household", nil, withCookie(c)), http.StatusOK)
	wantStatus(t, e.webDo("GET", "/household/profiles/"+itoa(f.pa)+"/dependents", nil, withCookie(c)), http.StatusOK)
	wantStatus(t, e.webDo("GET", "/devices", nil, withCookie(c)), http.StatusOK)

	wantStatus(t, e.confirmPassword(c, userPassword), http.StatusNoContent)
	for _, r := range routes {
		w := e.webDo(r.method, r.path, r.body, withCookie(c))
		if w.Code != r.status {
			t.Errorf("%s %s after confirming = %d %s, want %d", r.method, r.path, w.Code, w.Body, r.status)
		}
	}
}

func TestRemoveOwnBrowserNeedsNoConfirmation(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("anna", e.household("Home"), 0, true)
	c := e.webCookie("anna")
	e.webCookie("anna")
	devs := e.browserDevices(u.ID)
	if len(devs) != 2 {
		t.Fatalf("browser devices = %d", len(devs))
	}
	// The other browser first, then the current one (which signs out).
	for _, d := range []int64{devs[1].id, devs[0].id} {
		wantStatus(t, e.webDo("DELETE", "/devices/"+itoa(d), nil, withCookie(c)), http.StatusNoContent)
	}
}

func TestConfirmationExpiresAfterTenMinutes(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	c := e.confirmedCookie("mia")
	body := map[string]any{"name": "New"}
	e.clock.add(9*time.Minute + 59*time.Second)
	wantStatus(t, e.webDo("POST", "/household/profiles", body, withCookie(c)), http.StatusCreated)
	e.clock.add(time.Second)
	wantConfirmationRequired(t, e.webDo("POST", "/household/profiles", body, withCookie(c)))
	// Confirming again opens a new 10 minutes.
	wantStatus(t, e.confirmPassword(c, userPassword), http.StatusNoContent)
	wantStatus(t, e.webDo("POST", "/household/profiles", body, withCookie(c)), http.StatusCreated)
}

func TestConfirmationIsPerSession(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	a, b := e.webCookie("mia"), e.webCookie("mia")
	wantStatus(t, e.confirmPassword(a, userPassword), http.StatusNoContent)
	wantStatus(t, e.webDo("POST", "/household/profiles", map[string]any{"name": "A"}, withCookie(a)), http.StatusCreated)
	wantConfirmationRequired(t, e.webDo("POST", "/household/profiles", map[string]any{"name": "B"}, withCookie(b)))
}

func TestConfirmationEndsWithSignIn(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	c := e.confirmedCookie("mia")
	// Signing in again (replacing the session) starts unconfirmed.
	w := e.webLogin("mia", userPassword, true, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	n := userCookieFrom(t, w)
	wantConfirmationRequired(t, e.webDo("POST", "/household/profiles", map[string]any{"name": "A"}, withCookie(n)))
}

func TestConfirmPasswordWrong401(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	c := e.webCookie("mia")
	w := e.confirmPassword(c, "not-the-password")
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeInvalidCredentials)
	wantConfirmationRequired(t, e.webDo("POST", "/household/profiles", map[string]any{"name": "A"}, withCookie(c)))
}

func TestConfirmPasswordNeedsSignIn(t *testing.T) {
	e := newEnv(t)
	w := e.webDo("POST", "/me/confirm-password", map[string]string{"password": userPassword})
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
}

func TestConfirmPasswordRateLimited(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	c := e.webCookie("mia")
	for i := 0; i < 5; i++ {
		wantStatus(t, e.confirmPassword(c, "not-the-password"), http.StatusUnauthorized)
	}
	w := e.confirmPassword(c, userPassword)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	// Shared with the password change: same user, same limit.
	wantStatus(t, e.changePassword(c, userPassword, "another-long-password"), http.StatusTooManyRequests)
	e.clock.add(time.Minute)
	wantStatus(t, e.confirmPassword(c, userPassword), http.StatusNoContent)
}

func TestConfirmPasswordRightRefunds(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	c := e.webCookie("mia")
	for i := 0; i < 4; i++ {
		wantStatus(t, e.confirmPassword(c, "not-the-password"), http.StatusUnauthorized)
		wantStatus(t, e.confirmPassword(c, userPassword), http.StatusNoContent)
	}
}
