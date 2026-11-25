package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/admins"
)

type adminJSONTest struct {
	ID                 int64   `json:"id"`
	Username           string  `json:"username"`
	MustChangePassword bool    `json:"mustChangePassword"`
	CreatedAt          string  `json:"createdAt"`
	LastLoginAt        *string `json:"lastLoginAt"`
	You                bool    `json:"you"`
}

type loginJSONTest struct {
	Admin              adminJSONTest `json:"admin"`
	MustChangePassword bool          `json:"mustChangePassword"`
}

type sessionJSONTest struct {
	ID           int64  `json:"id"`
	CreatedAt    string `json:"createdAt"`
	LastSeenAt   string `json:"lastSeenAt"`
	UserAgent    string `json:"userAgent"`
	StaySignedIn bool   `json:"staySignedIn"`
	Current      bool   `json:"current"`
}

func TestSetupCreatesAdminAndSignsIn(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
	wantStatus(t, w, 200)
	if decodeBody[map[string]bool](t, w)["setUp"] {
		t.Fatal("setUp must be false before setup")
	}
	for _, c := range []struct {
		body map[string]string
		code string
	}{
		{map[string]string{"serverName": "Home", "username": "x", "password": "secret-password"}, "invalid_username"},
		{map[string]string{"serverName": "Home", "username": "jesse", "password": "short"}, "password_too_short"},
		{map[string]string{"serverName": "Home", "username": "jesse", "password": strings.Repeat("a", 1025)}, "password_too_long"},
		{map[string]string{"serverName": " ", "username": "jesse", "password": "secret-password"}, "invalid_server_name"},
		{map[string]string{"serverName": strings.Repeat("n", 65), "username": "jesse", "password": "secret-password"}, "invalid_server_name"},
	} {
		w = e.do(e.admin, "POST", "/admin/api/v1/setup", c.body, withRemote("192.168.3.1:1"))
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
	if n, _ := admins.New(e.db, nil).Count(context.Background()); n != 0 {
		t.Fatalf("%d admins after invalid setups", n)
	}

	w = e.do(e.admin, "POST", "/admin/api/v1/setup",
		map[string]string{"serverName": " Home ", "username": " Jesse ", "password": "secret-password"})
	wantStatus(t, w, http.StatusCreated)
	created := decodeBody[map[string]adminJSONTest](t, w)["admin"]
	if created.Username != "jesse" || created.ID == 0 || created.MustChangePassword {
		t.Fatalf("setup admin = %s", w.Body)
	}
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin" || c.MaxAge != 30*24*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	if n := e.api.serverName(context.Background()); n != "Home" {
		t.Fatalf("server name = %q", n)
	}

	w = e.as(c, "GET", "/me", nil)
	wantStatus(t, w, 200)
	me := decodeBody[adminJSONTest](t, w)
	if me.ID != created.ID || me.Username != "jesse" || me.MustChangePassword || me.CreatedAt == "" {
		t.Fatalf("me = %s", w.Body)
	}
	if _, err := time.Parse(time.RFC3339, me.CreatedAt); err != nil {
		t.Fatalf("createdAt %q: %v", me.CreatedAt, err)
	}

	w = e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
	if !decodeBody[map[string]bool](t, w)["setUp"] {
		t.Fatal("setUp must be true after setup")
	}
	w = e.do(e.admin, "POST", "/admin/api/v1/setup",
		map[string]string{"serverName": "Other", "username": "mallory", "password": "secret-password"})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "already_set_up")
	if n := e.api.serverName(context.Background()); n != "Home" {
		t.Fatalf("second setup changed the server name to %q", n)
	}
	wantStatus(t, e.login("mallory", "secret-password", false), http.StatusUnauthorized)
}

func TestLoginWithUsername(t *testing.T) {
	e := newEnv(t)
	w := e.login("admin", "secret-password", false)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "not_set_up")
	e.setupAdmin()

	wrong := e.login("admin", "wrong-password", false)
	wantStatus(t, wrong, http.StatusUnauthorized)
	wantError(t, wrong, "invalid_credentials")
	unknown := e.login("nobody", "secret-password", false)
	wantStatus(t, unknown, http.StatusUnauthorized)
	if wrong.Body.String() != unknown.Body.String() {
		t.Fatalf("wrong password %q and unknown user %q differ", wrong.Body, unknown.Body)
	}
	if len(wrong.Result().Cookies()) != 0 {
		t.Fatal("a failed sign-in must not set a cookie")
	}

	w = e.login("  ADMIN ", "secret-password", false, withHeader("User-Agent", "Firefox"))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[loginJSONTest](t, w)
	if got.Admin.Username != "admin" || got.MustChangePassword || got.Admin.LastLoginAt == nil {
		t.Fatalf("login = %s", w.Body)
	}
	c := cookieFrom(t, w)
	wantStatus(t, e.as(c, "GET", "/me", nil), 200)

	// The lockout counts per username and address: wrong passwords from
	// many other addresses do not lock the account (e.login signs in from
	// a new address each time). Locking one address: see
	// TestAdminLockoutDoesNotBlockOtherAddresses.
	for range 10 {
		e.login("admin", "wrong-password", false)
	}
	wantStatus(t, e.login("admin", "secret-password", false), http.StatusOK)
}

func TestStaySignedInCookie(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	stay := e.loginCookie("admin", "secret-password", true)
	if stay.MaxAge != 30*24*3600 || !stay.HttpOnly || stay.SameSite != http.SameSiteStrictMode || stay.Path != "/admin" {
		t.Fatalf("stay cookie = %+v", stay)
	}
	brief := e.loginCookie("admin", "secret-password", false)
	if brief.MaxAge != 0 || !brief.Expires.IsZero() || !brief.HttpOnly || brief.SameSite != http.SameSiteStrictMode || brief.Path != "/admin" {
		t.Fatalf("session cookie = %+v", brief)
	}
	// Without "stay signed in" the server forgets the session after 12 h
	// without use.
	e.clock.add(13 * time.Hour)
	wantStatus(t, e.as(brief, "GET", "/me", nil), http.StatusUnauthorized)
	wantStatus(t, e.as(stay, "GET", "/me", nil), 200)
}

func TestMustChangePasswordGate(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/admins", map[string]string{"username": "bob"})
	wantStatus(t, w, http.StatusCreated)
	temp := decodeBody[map[string]any](t, w)["temporaryPassword"].(string)

	w = e.login("bob", temp, false)
	wantStatus(t, w, http.StatusOK)
	if !decodeBody[loginJSONTest](t, w).MustChangePassword {
		t.Fatalf("login = %s", w.Body)
	}
	bob := cookieFrom(t, w)

	for _, r := range []struct{ method, path string }{
		{"GET", "/libraries"}, {"GET", "/admins"}, {"POST", "/admins"}, {"GET", "/me/sessions"},
		{"DELETE", "/me/sessions?others=true"}, {"GET", "/status"}, {"PUT", "/settings"},
	} {
		w = e.as(bob, r.method, r.path, map[string]string{"username": "carol"})
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, "password_change_required")
	}
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/setup", nil, withCookie(bob)), 200)
	w = e.as(bob, "GET", "/me", nil)
	wantStatus(t, w, 200)
	if !decodeBody[adminJSONTest](t, w).MustChangePassword {
		t.Fatalf("me = %s", w.Body)
	}
	// Signing out works during the gate.
	other := e.loginCookie("bob", temp, false)
	wantStatus(t, e.as(other, "POST", "/logout", nil), http.StatusNoContent)

	w = e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": "not-it-at-all", "newPassword": "bobs-new-password"})
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "invalid_credentials")
	w = e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": "short"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "password_too_short")
	wantStatus(t, e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": "bobs-new-password"}), http.StatusNoContent)

	wantStatus(t, e.as(bob, "GET", "/libraries", nil), 200)
	if decodeBody[adminJSONTest](t, e.as(bob, "GET", "/me", nil)).MustChangePassword {
		t.Fatal("mustChangePassword still set after the change")
	}
	wantStatus(t, e.login("bob", temp, false), http.StatusUnauthorized)
	if decodeBody[loginJSONTest](t, e.login("bob", "bobs-new-password", false)).MustChangePassword {
		t.Fatal("mustChangePassword after sign-in with the new password")
	}
}

func TestChangePasswordRevokesOtherSessions(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	first := e.adminCookie
	second := e.loginCookie("admin", "secret-password", false)
	wantStatus(t, e.as(second, "PUT", "/me/password",
		map[string]string{"currentPassword": "secret-password", "newPassword": "brand-new-password"}), http.StatusNoContent)
	wantStatus(t, e.as(first, "GET", "/me", nil), http.StatusUnauthorized)
	wantStatus(t, e.as(second, "GET", "/me", nil), 200)
	wantStatus(t, e.login("admin", "secret-password", false), http.StatusUnauthorized)
	wantStatus(t, e.login("admin", "brand-new-password", false), 200)
}

func TestChangePasswordRateLimited(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for range 5 {
		w := e.adminDo("PUT", "/me/password", map[string]string{"currentPassword": "wrong-password", "newPassword": "brand-new-password"})
		wantStatus(t, w, http.StatusUnauthorized)
	}
	ok := map[string]string{"currentPassword": "secret-password", "newPassword": "brand-new-password"}
	w := e.adminDo("PUT", "/me/password", ok)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
	// Per admin: another admin is not affected.
	temp := decodeBody[map[string]any](t, e.adminDo("POST", "/admins", map[string]string{"username": "bob"}))["temporaryPassword"].(string)
	bob := e.loginCookie("bob", temp, false)
	wantStatus(t, e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": "bobs-new-password"}), http.StatusNoContent)

	e.clock.add(15 * time.Minute)
	wantStatus(t, e.adminDo("PUT", "/me/password", ok), http.StatusNoContent)
}

func TestMySessions(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	phone := e.loginCookie("admin", "secret-password", false, withHeader("User-Agent", "Phone browser"))
	laptop := e.loginCookie("admin", "secret-password", true, withHeader("User-Agent", "Laptop browser"))

	w := e.as(phone, "GET", "/me/sessions", nil)
	wantStatus(t, w, 200)
	list := decodeBody[[]sessionJSONTest](t, w)
	if len(list) != 3 {
		t.Fatalf("sessions = %s", w.Body)
	}
	var phoneID, laptopID int64
	currents := 0
	for _, s := range list {
		if s.Current {
			currents++
		}
		switch s.UserAgent {
		case "Phone browser":
			phoneID = s.ID
			if !s.Current || s.StaySignedIn {
				t.Errorf("phone session = %+v", s)
			}
		case "Laptop browser":
			laptopID = s.ID
			if s.Current || !s.StaySignedIn {
				t.Errorf("laptop session = %+v", s)
			}
		}
		if _, err := time.Parse(time.RFC3339, s.LastSeenAt); err != nil {
			t.Errorf("lastSeenAt %q", s.LastSeenAt)
		}
	}
	if currents != 1 || phoneID == 0 || laptopID == 0 {
		t.Fatalf("sessions = %s", w.Body)
	}

	wantStatus(t, e.as(phone, "DELETE", "/me/sessions/"+itoa(laptopID), nil), http.StatusNoContent)
	wantStatus(t, e.as(laptop, "GET", "/me", nil), http.StatusUnauthorized)
	w = e.as(phone, "DELETE", "/me/sessions/"+itoa(laptopID), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "admin_session_not_found")

	// Another admin's session cannot be revoked through /me.
	temp := decodeBody[map[string]any](t, e.adminDo("POST", "/admins", map[string]string{"username": "bob"}))["temporaryPassword"].(string)
	bob := e.loginCookie("bob", temp, false)
	wantStatus(t, e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": "bobs-new-password"}), http.StatusNoContent)
	bobSessions := decodeBody[[]sessionJSONTest](t, e.as(bob, "GET", "/me/sessions", nil))
	w = e.as(phone, "DELETE", "/me/sessions/"+itoa(bobSessions[0].ID), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "admin_session_not_found")
	wantStatus(t, e.as(bob, "GET", "/me", nil), 200)

	wantStatus(t, e.as(phone, "DELETE", "/me/sessions?others=true", nil), http.StatusNoContent)
	wantStatus(t, e.as(e.adminCookie, "GET", "/me", nil), http.StatusUnauthorized)
	wantStatus(t, e.as(phone, "GET", "/me", nil), 200)
	wantStatus(t, e.as(bob, "GET", "/me", nil), 200)
	if l := decodeBody[[]sessionJSONTest](t, e.as(phone, "GET", "/me/sessions", nil)); len(l) != 1 || l[0].ID != phoneID {
		t.Fatalf("after revoking the others: %+v", l)
	}

	// Revoking the current session signs out.
	w = e.as(phone, "DELETE", "/me/sessions/"+itoa(phoneID), nil)
	wantStatus(t, w, http.StatusNoContent)
	if c := cookieFrom(t, w); c.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	wantStatus(t, e.as(phone, "GET", "/me", nil), http.StatusUnauthorized)
}

func TestAdminsCRUD(t *testing.T) {
	var logs bytes.Buffer
	e := newEnv(t, func(c *Config) {
		c.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	e.setupAdmin()

	w := e.adminDo("POST", "/admins", map[string]string{"username": " Bob "})
	wantStatus(t, w, http.StatusCreated)
	created := decodeBody[struct {
		Admin             adminJSONTest `json:"admin"`
		TemporaryPassword string        `json:"temporaryPassword"`
	}](t, w)
	if created.Admin.Username != "bob" || !created.Admin.MustChangePassword || created.TemporaryPassword == "" {
		t.Fatalf("created = %s", w.Body)
	}
	w = e.adminDo("POST", "/admins", map[string]string{"username": "BOB"})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "username_taken")
	w = e.adminDo("POST", "/admins", map[string]string{"username": "b"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_username")

	w = e.adminDo("GET", "/admins", nil)
	wantStatus(t, w, 200)
	list := decodeBody[[]adminJSONTest](t, w)
	if len(list) != 2 || list[0].Username != "admin" || !list[0].You || list[1].Username != "bob" || list[1].You ||
		!list[1].MustChangePassword || list[1].LastLoginAt != nil || list[1].CreatedAt == "" {
		t.Fatalf("admins = %s", w.Body)
	}
	me := list[0]

	// Reset: bob's sessions end, the new temporary password signs in.
	bob := e.loginCookie("bob", created.TemporaryPassword, false)
	w = e.adminDo("POST", "/admins/"+itoa(created.Admin.ID)+"/reset-password", nil)
	wantStatus(t, w, 200)
	temp := decodeBody[map[string]string](t, w)["temporaryPassword"]
	if temp == "" || temp == created.TemporaryPassword {
		t.Fatalf("reset = %s", w.Body)
	}
	wantStatus(t, e.as(bob, "GET", "/me", nil), http.StatusUnauthorized)
	wantStatus(t, e.login("bob", created.TemporaryPassword, false), http.StatusUnauthorized)
	if !decodeBody[loginJSONTest](t, e.login("bob", temp, false)).MustChangePassword {
		t.Fatal("must change the password after a reset")
	}
	w = e.adminDo("POST", "/admins/999/reset-password", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "admin_not_found")

	w = e.adminDo("DELETE", "/admins/"+itoa(me.ID), nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "cannot_delete_self")
	w = e.adminDo("DELETE", "/admins/999", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "admin_not_found")
	wantStatus(t, e.adminDo("DELETE", "/admins/"+itoa(created.Admin.ID), nil), http.StatusNoContent)
	if l := decodeBody[[]adminJSONTest](t, e.adminDo("GET", "/admins", nil)); len(l) != 1 {
		t.Fatalf("after delete: %+v", l)
	}

	// The last administrator cannot be deleted. Over HTTP that only
	// happens when the acting admin was deleted mid-request (two admins
	// deleting each other), so the handler gets an actor that no longer
	// exists.
	r := httptest.NewRequest("DELETE", "/admin/api/v1/admins/"+itoa(me.ID), nil)
	r.SetPathValue("id", itoa(me.ID))
	r = r.WithContext(withAdminContext(r.Context(), adminContext{admin: admins.Admin{ID: me.ID + 1000}}))
	rec := httptest.NewRecorder()
	e.api.deleteAdmin(rec, r)
	wantStatus(t, rec, http.StatusConflict)
	wantError(t, rec, "last_admin")

	for _, secret := range []string{created.TemporaryPassword, temp, "secret-password"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("a password is in the log: %s", logs.String())
		}
	}
}

func TestTVTokenStillRejected(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	devTok, sesTok, _ := e.tvSession()
	for _, tok := range []string{devTok, sesTok} {
		for _, path := range []string{"/me", "/me/sessions", "/admins", "/status"} {
			wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1"+path, nil, withBearer(tok)), http.StatusUnauthorized)
			w := e.do(e.admin, "GET", "/admin/api/v1"+path, nil, withCookie(&http.Cookie{Name: adminCookie, Value: tok}))
			wantStatus(t, w, http.StatusUnauthorized)
			wantError(t, w, "admin_unauthorized")
		}
	}
}

func TestSessionSurvivesRestart(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	cfg := e.cfg
	cfg.Admins = nil // a new store over the same database
	restarted := New(cfg)
	t.Cleanup(restarted.Wait)
	w := e.do(restarted.AdminHandler(), "GET", "/admin/api/v1/me", nil, withCookie(e.adminCookie))
	wantStatus(t, w, 200)
	if decodeBody[adminJSONTest](t, w).Username != "admin" {
		t.Fatalf("me = %s", w.Body)
	}
}

func TestChangePasswordRateLimitConcurrent(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	var wg sync.WaitGroup
	codes := make([]int, 15)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.adminDo("PUT", "/me/password",
				map[string]string{"currentPassword": "wrong-password", "newPassword": "brand-new-password"}).Code
		}()
	}
	wg.Wait()
	wrong, limited := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusUnauthorized:
			wrong++
		case http.StatusTooManyRequests:
			limited++
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if wrong > 5 || wrong+limited != 15 {
		t.Fatalf("%d wrong-password answers, %d limited; at most 5 checks allowed", wrong, limited)
	}
}

func TestChangePasswordRightAttemptsAreNotCounted(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// Right current password but a rejected new one: not a wrong attempt.
	for range 6 {
		w := e.adminDo("PUT", "/me/password", map[string]string{"currentPassword": "secret-password", "newPassword": "short"})
		wantStatus(t, w, http.StatusBadRequest)
	}
	for range 4 {
		wantStatus(t, e.adminDo("PUT", "/me/password",
			map[string]string{"currentPassword": "wrong-password", "newPassword": "brand-new-password"}), http.StatusUnauthorized)
	}
	wantStatus(t, e.adminDo("PUT", "/me/password",
		map[string]string{"currentPassword": "secret-password", "newPassword": "brand-new-password"}), http.StatusNoContent)
}

func TestNewPasswordMustDiffer(t *testing.T) {
	e := newEnv(t)
	temp := decodeBody[map[string]any](t, e.adminDo("POST", "/admins", map[string]string{"username": "bob"}))["temporaryPassword"].(string)
	bob := e.loginCookie("bob", temp, false)
	w := e.as(bob, "PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": temp})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "password_unchanged")
	w = e.as(bob, "GET", "/libraries", nil)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "password_change_required")
}

func TestCannotResetOwnPassword(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	me := decodeBody[adminJSONTest](t, e.adminDo("GET", "/me", nil))
	w := e.adminDo("POST", "/admins/"+itoa(me.ID)+"/reset-password", nil)
	wantStatus(t, w, http.StatusConflict)
	if msg := wantError(t, w, "cannot_reset_self"); !strings.Contains(msg, "PUT /me/password") {
		t.Fatalf("message %q does not point to PUT /me/password", msg)
	}
	// Nothing changed: still signed in with the old password.
	wantStatus(t, e.adminDo("GET", "/me", nil), 200)
	wantStatus(t, e.login("admin", "secret-password", false), 200)
}

func TestDeletedAdminSessionRejected(t *testing.T) {
	e := newEnv(t)
	temp := decodeBody[map[string]any](t, e.adminDo("POST", "/admins", map[string]string{"username": "bob"}))["temporaryPassword"].(string)
	bob := e.loginCookie("bob", temp, true)
	bobID := decodeBody[adminJSONTest](t, e.as(bob, "GET", "/me", nil)).ID
	wantStatus(t, e.adminDo("DELETE", "/admins/"+itoa(bobID), nil), http.StatusNoContent)
	w := e.as(bob, "GET", "/me", nil)
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "admin_unauthorized")
}

// onboardingDone is false after a fresh setup (the web UI then shows the
// onboarding), true on a migrated install, and settable in PUT /settings.
func TestOnboardingDone(t *testing.T) {
	e := newEnv(t)
	setup := func() map[string]bool {
		t.Helper()
		w := e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
		wantStatus(t, w, 200)
		m := decodeBody[map[string]bool](t, w)
		if _, ok := m["onboardingDone"]; !ok {
			t.Fatalf("GET /setup without onboardingDone: %s", w.Body)
		}
		return m
	}
	if s := setup(); s["setUp"] || s["onboardingDone"] {
		t.Fatalf("before setup: %v", s)
	}
	if s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)); s.OnboardingDone {
		t.Fatal("onboardingDone true after a fresh setup")
	}
	if s := setup(); !s["setUp"] || s["onboardingDone"] {
		t.Fatalf("after setup: %v", s)
	}

	w := e.adminDo("PUT", "/settings", map[string]any{"onboardingDone": true})
	wantStatus(t, w, 200)
	if !decodeBody[settingsJSON](t, w).OnboardingDone {
		t.Fatalf("PUT response = %s", w.Body)
	}
	if s := setup(); !s["onboardingDone"] {
		t.Fatalf("after PUT true: %v", s)
	}
	// Other fields leave it alone.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"language": "en-US"}), 200)
	if !decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)).OnboardingDone {
		t.Fatal("onboardingDone changed by another field")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"onboardingDone": false}), 200)
	if decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)).OnboardingDone || setup()["onboardingDone"] {
		t.Fatal("onboardingDone still true after PUT false")
	}
	w = e.adminDo("PUT", "/settings", map[string]any{"onboardingDone": "yes"})
	wantStatus(t, w, http.StatusBadRequest)

	// A migrated install (v5 writes onboarding_done = 'true').
	e.db.Exec(`INSERT INTO settings(key, value) VALUES('onboarding_done', 'true')
		ON CONFLICT(key) DO UPDATE SET value = 'true'`)
	if !setup()["onboardingDone"] {
		t.Fatal("migrated install: onboardingDone false")
	}
}
