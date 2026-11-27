package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/users"
)

const userPassword = "a-long-password" // the password of e.newUser

// webDo makes a TV-origin request to /api/v1/web/... from its own address
// (so the per-IP limits do not get in the way), with a JSON body type.
func (e *env) webDo(method, path string, body any, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	e.loginN++
	opts = append([]reqOpt{withRemote("192.168.3." + strconv.Itoa(e.loginN%250+1) + ":1"),
		withHeader("Content-Type", "application/json")}, opts...)
	return e.do(e.h, method, "/api/v1/web"+path, body, opts...)
}

func (e *env) webLogin(username, password string, stay bool, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.webDo("POST", "/login", map[string]any{"username": username, "password": password, "staySignedIn": stay}, opts...)
}

// webCookie signs username in on the TV origin and returns the user cookie.
func (e *env) webCookie(username string) *http.Cookie {
	e.t.Helper()
	w := e.webLogin(username, userPassword, false)
	wantStatus(e.t, w, http.StatusOK)
	return userCookieFrom(e.t, w)
}

func userCookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SecureUserCookie || c.Name == auth.PlainUserCookie {
			return c
		}
	}
	t.Fatalf("no user cookie set (%s)", w.Body)
	return nil
}

type browserDevice struct {
	id, household int64
	kind, name    string
	locked, user  sql.NullInt64
}

func (e *env) browserDevices(userID int64) []browserDevice {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT id, household_id, kind, name, locked_profile_id, user_id FROM devices WHERE user_id = ?`, userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []browserDevice
	for rows.Next() {
		var d browserDevice
		if err := rows.Scan(&d.id, &d.household, &d.kind, &d.name, &d.locked, &d.user); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

func TestWebLoginSetsStrictCookie(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	// Over TLS: the __Host- cookie (TestUserCookiePerScheme has plain http).
	w := e.webLogin("Anna", userPassword, false, withTLS, withHeader("User-Agent", "Firefox "+strings.Repeat("x", 300)))
	wantStatus(t, w, http.StatusOK)
	c := userCookieFrom(t, w)
	if c.Name != "__Host-yomi_user" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie = %+v, want __Host-yomi_user, HttpOnly, Secure, SameSite=Strict, Path=/, no Domain", c)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("CORS headers = %v; want * and never Allow-Credentials", w.Header())
	}
	if c.MaxAge != 0 || !c.Expires.IsZero() {
		t.Fatalf("without staySignedIn: MaxAge %d, Expires %v; want a browser-session cookie", c.MaxAge, c.Expires)
	}
	if !strings.HasPrefix(c.Value, "yu_") || strings.Contains(w.Body.String(), c.Value) {
		t.Fatalf("token %q: want yu_…, never in the body (%s)", c.Value, w.Body)
	}
	got := decodeBody[struct{ User userResp }](t, w).User
	if got.ID != u.ID || got.Username != "anna" || got.HouseholdID != hh {
		t.Fatalf("user = %+v", got)
	}
	devs := e.browserDevices(u.ID)
	if len(devs) != 1 {
		t.Fatalf("devices = %+v, want one browser device", devs)
	}
	d := devs[0]
	if d.kind != "browser" || d.household != hh || d.locked.Valid || d.user.Int64 != u.ID ||
		len(d.name) != maxUserAgentLen || !strings.HasPrefix(d.name, "Firefox ") {
		t.Fatalf("device = %+v", d)
	}

	w = e.webLogin("anna", userPassword, true, withTLS)
	wantStatus(t, w, http.StatusOK)
	c = userCookieFrom(t, w)
	if c.MaxAge != int(users.StaySignedInTTL.Seconds()) || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("with staySignedIn: cookie = %+v", c)
	}
}

func TestLoginErrorDoesNotRevealUsername(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	unknown := e.webLogin("nobody", userPassword, false)
	wrong := e.webLogin("anna", "wrong-password", false)
	if unknown.Code != wrong.Code || unknown.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user %d, wrong password %d; want both 401", unknown.Code, wrong.Code)
	}
	if a, b := wantError(t, unknown, apierr.CodeInvalidCredentials), wantError(t, wrong, apierr.CodeInvalidCredentials); a != b {
		t.Fatalf("messages differ: %q vs %q", a, b)
	}
	if len(unknown.Result().Cookies()) != 0 || len(wrong.Result().Cookies()) != 0 {
		t.Fatal("a failed sign-in set a cookie")
	}
	// An administrator's name and password (household made it) do not sign in as a user.
	w := e.webLogin("admin", "secret-password", false)
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeInvalidCredentials)
}

func TestWebLoginRateLimited(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	from := withRemote("10.1.1.1:5")
	for i := range 5 {
		w := e.webLogin("anna", "wrong-password", false, from)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	w := e.webLogin("anna", userPassword, false, from)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	// A successful sign-in gives its slot back: a household behind one
	// address can sign in many times; failed attempts keep counting.
	nat := withRemote("10.2.2.2:5")
	for i := range 8 {
		if w := e.webLogin("anna", userPassword, false, nat); w.Code != http.StatusOK {
			t.Fatalf("sign-in %d behind one address: %d %s", i+1, w.Code, w.Body)
		}
	}
	for range 5 {
		e.webLogin("anna", "wrong-password", false, nat)
	}
	wantStatus(t, e.webLogin("anna", userPassword, false, nat), http.StatusTooManyRequests)
	// Per address: another one still signs in; after a minute this one too.
	wantStatus(t, e.webLogin("anna", userPassword, false, withRemote("10.1.1.2:5")), http.StatusOK)
	e.clock.add(time.Minute)
	wantStatus(t, e.webLogin("anna", userPassword, false, from), http.StatusOK)
}

func TestWebAcceptAndPasswordLinkRateLimited(t *testing.T) {
	e := newEnv(t)
	from := withRemote("10.1.1.1:5")
	for _, path := range []string{"/invitations/nope/accept", "/password-links/nope"} {
		for i := range 5 {
			w := e.webDo("POST", path, map[string]string{"username": "anna", "password": userPassword}, from)
			if w.Code != http.StatusGone {
				t.Fatalf("%s attempt %d: %d %s", path, i+1, w.Code, w.Body)
			}
		}
		w := e.webDo("POST", path, map[string]string{"username": "anna", "password": userPassword}, from)
		wantStatus(t, w, http.StatusTooManyRequests)
		wantError(t, w, apierr.CodeRateLimited)
	}
}

func TestCookieWorksOnServerInfo(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p1, p2 := e.profileIn("Anna", hh), e.profileIn("Bram", hh)
	e.profileIn("Other", e.household("Elsewhere"))
	e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	w := e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	ps := decodeBody[struct{ Profiles []profileJSON }](t, w).Profiles
	if len(ps) != 2 || ps[0].ID != p1 || ps[1].ID != p2 {
		t.Fatalf("profiles = %+v, want the two of the household", ps)
	}
	// No cookie, or a made-up one: the TV's 401.
	for _, opt := range []reqOpt{func(*http.Request) {}, withCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: "yu_made-up"})} {
		w := e.do(e.h, "GET", "/api/v1/server", nil, opt)
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeUnauthorized)
	}
	// A TV's bearer token keeps working, and wins over a cookie.
	tv := e.pairIn("Living room", e.household("Elsewhere 2"))
	w = e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tv), withCookie(c))
	wantStatus(t, w, http.StatusOK)
	if ps := decodeBody[struct{ Profiles []profileJSON }](t, w).Profiles; len(ps) != 0 {
		t.Fatalf("bearer request saw the cookie's household: %+v", ps)
	}
}

func TestCookieProfileOnlyUserSeesOneProfile(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p1, p2 := e.profileIn("Anna", hh), e.profileIn("Bram", hh)
	u := e.newUser("bram", hh, p2, false)
	c := e.webCookie("bram")
	if devs := e.browserDevices(u.ID); len(devs) != 1 || devs[0].locked.Int64 != p2 {
		t.Fatalf("devices = %+v, want one locked to profile %d", devs, p2)
	}
	w := e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	if ps := decodeBody[struct{ Profiles []profileJSON }](t, w).Profiles; len(ps) != 1 || ps[0].ID != p2 {
		t.Fatalf("profiles = %+v, want only %d", ps, p2)
	}
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p1)+"/select", map[string]string{}, withCookie(c))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeProfileLocked)
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p2)+"/select", map[string]string{}, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	ses := decodeBody[map[string]string](t, w)["sessionToken"]
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusOK)
}

func TestCookiePostWithoutJSON415(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	noType := func(r *http.Request) { r.Header.Del("Content-Type") }
	form := withHeader("Content-Type", "application/x-www-form-urlencoded")
	for _, opt := range []reqOpt{noType, form} {
		w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withCookie(c), opt)
		wantStatus(t, w, http.StatusUnsupportedMediaType)
		wantError(t, w, apierr.CodeJSONRequired)
		w = e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{}, withCookie(c), opt)
		wantStatus(t, w, http.StatusUnsupportedMediaType)
		w = e.webDo("POST", "/logout", nil, withCookie(c), opt)
		wantStatus(t, w, http.StatusUnsupportedMediaType)
		wantError(t, w, apierr.CodeJSONRequired)
	}
	// GET needs no type; nor does a TV with a bearer token (unchanged).
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusOK)
	tv := e.pairIn("Living room", hh)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withBearer(tv), noType), http.StatusOK)
	// With the type the cookie request goes through, and the session is still there.
	wantStatus(t, e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withCookie(c)), http.StatusOK)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusOK)
}

func TestAdminCookieRejectedOnWeb(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	admin := e.adminCookie
	asUser := &http.Cookie{Name: auth.PlainUserCookie, Value: admin.Value}
	for _, c := range []*http.Cookie{admin, asUser} {
		w := e.webDo("GET", "/me", nil, withCookie(c))
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeUserUnauthorized)
		w = e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c))
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeUnauthorized)
	}
}

func TestRealUserCookieRejectedOnAdminAPI(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, true)
	c := e.webCookie("anna")
	for _, ck := range []*http.Cookie{c, {Name: adminCookie, Value: c.Value}} {
		w := e.do(e.h, "GET", "/admin/api/v1/users", nil, withCookie(ck))
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeAdminUnauthorized)
	}
}

func TestLogoutDeletesBrowserDevice(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	u := e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	other := e.webCookie("anna") // another browser of the same user stays
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	ses := decodeBody[map[string]string](t, w)["sessionToken"]
	if n := len(e.browserDevices(u.ID)); n != 2 {
		t.Fatalf("%d browser devices, want 2", n)
	}

	w = e.webDo("POST", "/logout", nil, withCookie(c))
	wantStatus(t, w, http.StatusNoContent)
	if cl := userCookieFrom(t, w); cl.MaxAge >= 0 || cl.Value != "" {
		t.Fatalf("logout cookie = %+v, want it cleared", cl)
	}
	if n := len(e.browserDevices(u.ID)); n != 1 {
		t.Fatalf("%d browser devices after logout, want 1", n)
	}
	var sessions int
	e.db.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE user_id = ?`, u.ID).Scan(&sessions)
	if sessions != 1 {
		t.Fatalf("%d user sessions after logout, want 1", sessions)
	}
	w = e.webDo("GET", "/me", nil, withCookie(c))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(other)), http.StatusOK)
	// Signing out again (or without a cookie) is not an error.
	wantStatus(t, e.webDo("POST", "/logout", nil, withCookie(c)), http.StatusNoContent)
	wantStatus(t, e.webDo("POST", "/logout", nil), http.StatusNoContent)
}

func TestRevokeAllEndsWebSessions(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	wantStatus(t, e.adminDo("DELETE", "/users/"+itoa(u.ID)+"/sessions", nil), http.StatusNoContent)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusUnauthorized)
	if devs := e.browserDevices(u.ID); len(devs) != 0 {
		t.Fatalf("devices = %+v, want none", devs)
	}
}

func TestWebMe(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Bram", hh)
	e.newUser("anna", hh, 0, true)
	e.newUser("bram", hh, p, false)
	type meResp struct {
		User      userResp
		Household struct {
			ID   int64
			Name string
		}
		Profile *profileJSON
	}
	m := decodeBody[meResp](t, e.webDo("GET", "/me", nil, withCookie(e.webCookie("anna"))))
	if m.User.Username != "anna" || !m.User.CanManage || m.Household.ID != hh || m.Household.Name != "Home" || m.Profile != nil {
		t.Fatalf("me = %+v", m)
	}
	m = decodeBody[meResp](t, e.webDo("GET", "/me", nil, withCookie(e.webCookie("bram"))))
	if m.User.Username != "bram" || m.Profile == nil || m.Profile.ID != p || m.Profile.Name != "Bram" {
		t.Fatalf("me = %+v", m)
	}
	w := e.webDo("GET", "/me", nil)
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
}

type webInvitationResp struct {
	Label      string
	ServerName string
	Household  *struct{ Name string }
	// NewHouseholdName is set when the invitation makes a new household.
	NewHouseholdName string
	Profile          *profileJSON
	InvitedBy        *string
	ExpiresAt        time.Time
}

func TestAcceptInvitationLogsIn(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	p := e.profileIn("Bram", hh)
	w := e.adminDo("POST", "/invitations", map[string]any{"label": "For Bram", "householdId": hh, "profileId": p})
	wantStatus(t, w, http.StatusCreated)
	link := decodeBody[struct{ URL string }](t, w).URL
	tok := link[strings.LastIndex(link, "/")+1:]

	w = e.webDo("GET", "/invitations/"+tok, nil)
	wantStatus(t, w, http.StatusOK)
	inv := decodeBody[webInvitationResp](t, w)
	if inv.Label != "For Bram" || inv.ServerName != "Yomi" || inv.Household == nil || inv.Household.Name != "Home" ||
		inv.NewHouseholdName != "" || inv.Profile == nil || inv.Profile.ID != p ||
		inv.InvitedBy == nil || *inv.InvitedBy != "admin" || !inv.ExpiresAt.Equal(e.clock.now().Add(users.InviteTTL)) {
		t.Fatalf("invitation = %+v", inv)
	}

	w = e.webDo("POST", "/invitations/"+tok+"/accept", map[string]string{"username": "Bram", "password": userPassword},
		withHeader("User-Agent", "Safari"), withTLS)
	wantStatus(t, w, http.StatusCreated)
	c := userCookieFrom(t, w)
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || strings.Contains(w.Body.String(), c.Value) {
		t.Fatalf("cookie = %+v (%s)", c, w.Body)
	}
	u := decodeBody[struct{ User userResp }](t, w).User
	if u.Username != "bram" || u.HouseholdID != hh || u.ProfileID == nil || *u.ProfileID != p {
		t.Fatalf("user = %+v", u)
	}
	if devs := e.browserDevices(u.ID); len(devs) != 1 || devs[0].locked.Int64 != p || devs[0].name != "Safari" {
		t.Fatalf("devices = %+v", devs)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withTLS, withCookie(c)), http.StatusOK)
	if evs := e.eventsOf("user_added"); len(evs) != 1 || evs[0].Data["username"] != "bram" || evs[0].Data["household"] != "Home" {
		t.Fatalf("user_added events = %+v", evs)
	}
	// Used up.
	w = e.webDo("GET", "/invitations/"+tok, nil)
	wantStatus(t, w, http.StatusGone)
	wantError(t, w, apierr.CodeInvitationInvalid)
}

func TestWebInvitationForNewHousehold(t *testing.T) {
	e := newEnv(t)
	_, tok, err := e.api.users.CreateInvitation(context.Background(), users.NewInvitation{NewHouseholdName: "Family"})
	if err != nil {
		t.Fatal(err)
	}
	inv := decodeBody[webInvitationResp](t, e.webDo("GET", "/invitations/"+tok, nil))
	if inv.Household != nil || inv.NewHouseholdName != "Family" || inv.Profile != nil || inv.InvitedBy != nil {
		t.Fatalf("invitation = %+v", inv)
	}
}

func TestAcceptInvalid410(t *testing.T) {
	e := newEnv(t)
	for _, req := range []struct{ method, path string }{
		{"GET", "/invitations/unknown"}, {"POST", "/invitations/unknown/accept"},
	} {
		w := e.webDo(req.method, req.path, map[string]string{"username": "anna", "password": userPassword})
		wantStatus(t, w, http.StatusGone)
		wantError(t, w, apierr.CodeInvitationInvalid)
	}
	_, tok, err := e.api.users.CreateInvitation(context.Background(), users.NewInvitation{HouseholdID: e.household("Home")})
	if err != nil {
		t.Fatal(err)
	}
	// The administrator "admin" exists (household made it), yet the name is free for users.
	for _, c := range []struct {
		username, password, code string
		status                   int
	}{
		{"x", userPassword, apierr.CodeInvalidUsername, 400},
		{"anna", "short", apierr.CodePasswordTooShort, 400},
		{"anna", strings.Repeat("x", 1025), apierr.CodePasswordTooLong, 400},
	} {
		w := e.webDo("POST", "/invitations/"+tok+"/accept", map[string]string{"username": c.username, "password": c.password})
		wantStatus(t, w, c.status)
		wantError(t, w, c.code)
	}
	e.newUser("taken", e.household("Other"), 0, false)
	w := e.webDo("POST", "/invitations/"+tok+"/accept", map[string]string{"username": "taken", "password": userPassword})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeUsernameTaken)
	// The refusals left the invitation open.
	wantStatus(t, e.webDo("POST", "/invitations/"+tok+"/accept", map[string]string{"username": "admin", "password": userPassword}), http.StatusCreated)
}

func TestPasswordLinkFlow(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("anna", e.household("Home"), 0, false)
	old := e.webCookie("anna")
	tok, _, err := e.api.users.CreatePasswordLink(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	w := e.webDo("GET", "/password-links/"+tok, nil)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]string](t, w); got["username"] != "anna" || len(got) != 1 {
		t.Fatalf("link = %v", got)
	}
	w = e.webDo("POST", "/password-links/"+tok, map[string]string{"password": "short"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, apierr.CodePasswordTooShort)

	w = e.webDo("POST", "/password-links/"+tok, map[string]string{"password": "a-new-password"})
	wantStatus(t, w, http.StatusOK)
	c := userCookieFrom(t, w)
	if got := decodeBody[struct{ User userResp }](t, w).User; got.ID != u.ID {
		t.Fatalf("user = %+v", got)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusOK)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(old)), http.StatusUnauthorized)
	if n := len(e.browserDevices(u.ID)); n != 1 {
		t.Fatalf("%d browser devices, want only the new one", n)
	}
	for _, m := range []string{"GET", "POST"} {
		w = e.webDo(m, "/password-links/"+tok, map[string]string{"password": "another-password"})
		wantStatus(t, w, http.StatusGone)
		wantError(t, w, apierr.CodePasswordLinkInvalid)
	}
	wantStatus(t, e.webLogin("anna", userPassword, false), http.StatusUnauthorized)
	wantStatus(t, e.webLogin("anna", "a-new-password", false), http.StatusOK)
}

func TestWebLoginReplacesCurrentSession(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	a := e.newUser("anna", hh, 0, false)
	e.newUser("bram", hh, 0, false)
	c := e.webCookie("anna")
	w := e.webLogin("bram", userPassword, false, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
	if devs := e.browserDevices(a.ID); len(devs) != 0 {
		t.Fatalf("anna's devices = %+v, want none", devs)
	}
}

func TestExpiredSessionDeviceRemovedAtNextSignIn(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	u := e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	e.clock.add(users.IdleTTL + time.Minute)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusUnauthorized)
	e.webCookie("anna")
	if devs := e.browserDevices(u.ID); len(devs) != 1 {
		t.Fatalf("devices = %+v, want only the new one", devs)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM session_tokens`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d profile sessions left of the expired browser", n)
	}
}

func TestTwoUserCookiesRejected(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	tossed := &http.Cookie{Name: c.Name, Value: "yu_tossed"}
	for _, pair := range [][2]*http.Cookie{{tossed, c}, {c, c}} {
		opts := []reqOpt{withCookie(pair[0]), withCookie(pair[1])}
		w := e.webDo("GET", "/me", nil, opts...)
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeUserUnauthorized)
		wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, opts...), http.StatusUnauthorized)
	}
	// The other scheme's name means nothing here.
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(&http.Cookie{Name: auth.SecureUserCookie, Value: c.Value})), http.StatusUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusOK)
}
