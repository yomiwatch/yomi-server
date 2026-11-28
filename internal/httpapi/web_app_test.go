package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// appLogin signs username in as the iOS app and returns the response.
func (e *env) appLogin(username, password string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.webDo("POST", "/login", map[string]any{"username": username, "password": password,
		"client": "ios", "deviceName": "iPhone van Sanne"}, opts...)
}

// appToken signs username in as the iOS app and returns its user token.
func (e *env) appToken(username, password string) string {
	e.t.Helper()
	w := e.appLogin(username, password)
	wantStatus(e.t, w, http.StatusOK)
	return wantAppAnswer(e.t, w)
}

// wantAppAnswer checks an app sign-in answer (a yu_ token in the body, no
// cookie) and returns the token.
func wantAppAnswer(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if sc := w.Header().Values("Set-Cookie"); len(sc) != 0 {
		t.Fatalf("app sign-in set a cookie: %v", sc)
	}
	body := decodeBody[struct {
		User  *userResp
		Token string
	}](t, w)
	if body.User == nil || !strings.HasPrefix(body.Token, accounts.UserTokenPrefix) {
		t.Fatalf("answer = %s, want user and a yu_ token", w.Body)
	}
	return body.Token
}

func TestAppLoginReturnsTokenWithoutCookie(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("sanne", e.household("Home"), 0, false)
	w := e.appLogin("sanne", userPassword, withHeader("User-Agent", "Yomi/1.0 CFNetwork"))
	wantStatus(t, w, http.StatusOK)
	tok := wantAppAnswer(t, w)
	devs := e.browserDevices(u.ID)
	if len(devs) != 1 || devs[0].kind != "browser" || devs[0].name != "iPhone van Sanne" {
		t.Fatalf("devices = %+v, want one browser device named iPhone van Sanne", devs)
	}
	var app, stay bool
	if err := e.db.QueryRow(`SELECT app, stay_signed_in FROM user_sessions WHERE token_hash = ? AND device_id = ?`,
		accounts.HashSecret(tok), devs[0].id).Scan(&app, &stay); err != nil {
		t.Fatal(err)
	}
	if !app || stay {
		t.Fatalf("session app = %v, stay = %v; want an app session", app, stay)
	}
}

func TestAppLoginDeviceName(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("sanne", e.household("Home"), 0, false)
	wantStatus(t, e.webDo("POST", "/login", map[string]any{"username": "sanne", "password": userPassword, "client": "ios"}), http.StatusOK)
	wantStatus(t, e.webDo("POST", "/login", map[string]any{"username": "sanne", "password": userPassword, "client": "ios",
		"deviceName": strings.Repeat("é", 200)}), http.StatusOK)
	devs := e.browserDevices(u.ID)
	var plain, cut int
	for _, d := range devs {
		switch {
		case d.name == "iPhone":
			plain++
		case len(d.name) <= maxUserAgentLen && len(d.name) >= maxUserAgentLen-1 && utf8.ValidString(d.name) &&
			strings.Trim(d.name, "é") == "":
			cut++
		}
	}
	if len(devs) != 2 || plain != 1 || cut != 1 {
		t.Fatalf("devices = %+v, want iPhone and a cut-off name", devs)
	}
}

func TestAppLoginUnknownClientIsWebLogin(t *testing.T) {
	e := newEnv(t)
	e.newUser("sanne", e.household("Home"), 0, false)
	for _, body := range []map[string]any{
		{"username": "sanne", "password": userPassword, "client": "android", "deviceName": "Pixel"},
		{"username": "sanne", "password": userPassword},
	} {
		w := e.webDo("POST", "/login", body)
		wantStatus(t, w, http.StatusOK)
		c := userCookieFrom(t, w)
		if m := decodeBody[map[string]any](t, w); m["token"] != nil || strings.Contains(w.Body.String(), c.Value) {
			t.Fatalf("web sign-in %v answered %s", body, w.Body)
		}
	}
}

func TestAppBearerWorksOnUserAndDeviceRoutes(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Sanne", hh)
	e.newUser("sanne", hh, 0, false)
	tok := e.appToken("sanne", userPassword)
	w := e.webDo("GET", "/me", nil, withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct{ User userResp }](t, w).User; got.Username != "sanne" {
		t.Fatalf("me = %+v", got)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok)), http.StatusOK)
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{}, withBearer(tok)), http.StatusOK)
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	ses := decodeBody[map[string]string](t, w)["sessionToken"]
	if !strings.HasPrefix(ses, "ys_") {
		t.Fatalf("session token = %q", ses)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusOK)
}

func TestAppBearerWinsOverCookie(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	e.newUser("bram", hh, 0, false)
	c := e.webCookie("anna")
	tok := e.appToken("bram", userPassword)
	w := e.webDo("GET", "/me", nil, withCookie(c), withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct{ User userResp }](t, w).User; got.Username != "bram" {
		t.Fatalf("me = %+v, want bram", got)
	}
	// An unknown yu_ bearer does not fall back to the cookie.
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c), withBearer("yu_unknown")), http.StatusUnauthorized)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c), withBearer("yu_unknown")), http.StatusUnauthorized)
}

func TestAppBearerRejectedByAdminAPI(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	tok := e.appToken("admin", "secret-password")
	w := e.do(e.h, "GET", "/admin/api/v1/status", nil, withBearer(tok))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeAdminUnauthorized)
	// Nor does it sign the admin screen in.
	w = e.do(e.h, "GET", "/admin/api/v1/session", nil, withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	if decodeBody[map[string]any](t, w)["user"] != nil {
		t.Fatalf("session = %s, want no user", w.Body)
	}
}

func TestAppLogoutAndEndSessions(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	tok := e.appToken("uma", userPassword)
	w := e.webDo("POST", "/logout", map[string]any{}, withBearer(tok))
	wantStatus(t, w, http.StatusNoContent)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusUnauthorized)
	wantError(t, e.webDo("GET", "/me", nil, withBearer(tok)), apierr.CodeUserUnauthorized)
	if devs := e.browserDevices(f.uma.ID); len(devs) != 0 {
		t.Fatalf("devices after logout = %+v", devs)
	}

	tok = e.appToken("uma", userPassword)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
	wantStatus(t, f.do("DELETE", "/users/"+itoa(f.uma.ID)+"/sessions", nil), http.StatusNoContent)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusUnauthorized)
}

// A new sign-in with the app's bearer ends that app session first, as a
// browser's cookie does.
func TestAppLoginEndsBearerSession(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("sanne", e.household("Home"), 0, false)
	old := e.appToken("sanne", userPassword)
	w := e.appLogin("sanne", userPassword, withBearer(old))
	wantStatus(t, w, http.StatusOK)
	tok := wantAppAnswer(t, w)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(old)), http.StatusUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
	if devs := e.browserDevices(u.ID); len(devs) != 1 {
		t.Fatalf("devices = %+v, want only the new one", devs)
	}
}

func TestAppAcceptInvitationAndPasswordLinkReturnToken(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	_, inv, err := e.api.users.CreateInvitation(context.Background(), users.NewInvitation{HouseholdID: hh})
	if err != nil {
		t.Fatal(err)
	}
	w := e.webDo("POST", "/invitations/"+inv+"/accept", map[string]any{"username": "sanne", "password": userPassword,
		"client": "ios", "deviceName": "iPhone van Sanne"})
	wantStatus(t, w, http.StatusCreated)
	tok := wantAppAnswer(t, w)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
	uid := decodeBody[struct{ User userResp }](t, w).User.ID
	if devs := e.browserDevices(uid); len(devs) != 1 || devs[0].name != "iPhone van Sanne" {
		t.Fatalf("devices = %+v", devs)
	}

	link, _, err := e.api.users.CreatePasswordLink(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	w = e.webDo("POST", "/password-links/"+link, map[string]any{"password": "a-new-password", "client": "ios"})
	wantStatus(t, w, http.StatusOK)
	tok2 := wantAppAnswer(t, w)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok2)), http.StatusOK)
}

// A profile session of the app's device lasts as long as the app session:
// unused for more than AppIdleTTL it is refused and the device removed.
func TestAppProfileSessionEndsWithIdleAppSession(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Sanne", hh)
	u := e.newUser("sanne", hh, 0, false)
	tok := e.appToken("sanne", userPassword)
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	ses := decodeBody[map[string]string](t, w)["sessionToken"]
	// Unused for 89 days (a web session would be long gone): still fine.
	now := e.clock.now().Unix()
	if _, err := e.db.Exec(`UPDATE user_sessions SET last_seen_at = ? WHERE user_id = ?`, now-89*86400, u.ID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusOK)
	e.auth.WaitTouches()
	if _, err := e.db.Exec(`UPDATE user_sessions SET last_seen_at = ? WHERE user_id = ?`, now-91*86400, u.ID); err != nil {
		t.Fatal(err)
	}
	w = e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUnauthorized)
	if devs := e.browserDevices(u.ID); len(devs) != 0 {
		t.Fatalf("devices = %+v, want the app device removed", devs)
	}
}

// An app token is a bearer token only: sent as the user cookie it counts
// as signed out, on the admin API and on the TV and web API alike.
func TestAppTokenAsCookieRefused(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	tok := e.appToken("admin", "secret-password")
	for _, tc := range []struct {
		name string
		opts []reqOpt
	}{
		{auth.PlainUserCookie, []reqOpt{withCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: tok})}},
		{auth.SecureUserCookie, []reqOpt{withTLS, withCookie(&http.Cookie{Name: auth.SecureUserCookie, Value: tok})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(e.h, "GET", "/admin/api/v1/status", nil, tc.opts...)
			wantStatus(t, w, http.StatusUnauthorized)
			wantError(t, w, apierr.CodeAdminUnauthorized)
			w = e.do(e.h, "GET", "/admin/api/v1/session", nil, tc.opts...)
			wantStatus(t, w, http.StatusOK)
			if decodeBody[map[string]any](t, w)["user"] != nil {
				t.Fatalf("session = %s, want no user", w.Body)
			}
			w = e.do(e.h, "GET", "/api/v1/server", nil, tc.opts...)
			wantStatus(t, w, http.StatusUnauthorized)
			wantStatus(t, e.webDo("GET", "/me", nil, tc.opts...), http.StatusUnauthorized)
		})
	}
	// Still fine as a bearer.
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok)), http.StatusOK)
}

// And the other way round: a browser's cookie token is no bearer token.
func TestWebTokenAsBearerRefused(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(c.Value)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(c.Value)), http.StatusUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusOK)
}

func TestAppBearerPasswordChangeRequired(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("sanne", e.household("Home"), 0, false)
	tok := e.appToken("sanne", userPassword)
	if _, err := e.db.Exec(`UPDATE users SET must_change_password = 1 WHERE id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodePasswordChangeRequired)
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
}

// A manager removing another user's app device ends that app's bearer.
func TestManagerRemovingAppDeviceEndsBearer(t *testing.T) {
	f := newHouseholdFixture(t)
	e := f.e
	tok := e.appToken("uma", userPassword)
	devs := e.browserDevices(f.uma.ID)
	if len(devs) != 1 {
		t.Fatalf("devices = %+v, want the app device", devs)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withBearer(tok)), http.StatusOK)
	wantStatus(t, e.webDo("DELETE", "/devices/"+itoa(devs[0].id), nil, withCookie(f.cm)), http.StatusNoContent)
	w := e.webDo("GET", "/me", nil, withBearer(tok))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
}
