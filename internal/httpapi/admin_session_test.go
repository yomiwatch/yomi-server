package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

// sessionResp is GET /admin/api/v1/session.
type sessionResp struct {
	SetUp          bool `json:"setUp"`
	OnboardingDone bool `json:"onboardingDone"`
	User           *struct {
		ID                 int64  `json:"id"`
		Username           string `json:"username"`
		IsAdmin            bool   `json:"isAdmin"`
		MustChangePassword bool   `json:"mustChangePassword"`
	} `json:"user"`
}

func (e *env) adminSession(opts ...reqOpt) sessionResp {
	e.t.Helper()
	w := e.do(e.h, "GET", "/admin/api/v1/session", nil, opts...)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[sessionResp](e.t, w)
}

func TestSetupCreatesAdminUser(t *testing.T) {
	e := newEnv(t)
	if s := e.adminSession(); s.SetUp || s.User != nil {
		t.Fatalf("before setup: %+v", s)
	}
	w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"))
	wantStatus(t, w, http.StatusCreated)
	c := userCookieFrom(t, w)
	if c.Name != auth.PlainUserCookie || c.Secure || c.Path != "/" || c.MaxAge <= 0 {
		t.Fatalf("setup cookie = %+v, want a lasting %s", c, auth.PlainUserCookie)
	}
	for _, ck := range w.Result().Cookies() {
		if ck.Name == "yomi_admin" {
			t.Fatal("setup still sets the admin cookie")
		}
	}
	created := decodeBody[struct {
		User struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			IsAdmin  bool   `json:"isAdmin"`
		} `json:"user"`
	}](t, w)
	if created.User.Username != "admin" || !created.User.IsAdmin {
		t.Fatalf("setup body = %s", w.Body)
	}
	s := e.adminSession(withCookie(c))
	if !s.SetUp || s.User == nil || s.User.Username != "admin" || !s.User.IsAdmin || s.User.MustChangePassword {
		t.Fatalf("session = %+v", s)
	}
	var hh int64
	if err := e.db.QueryRow(`SELECT household_id FROM users WHERE username = 'admin'`).Scan(&hh); err != nil || hh != 1 {
		t.Fatalf("household = %d, %v; want 1", hh, err)
	}
	// The session's browser device is in household 1 too.
	if devs := e.browserDevices(created.User.ID); len(devs) != 1 || devs[0].household != 1 {
		t.Fatalf("browser devices = %+v", devs)
	}
	wantStatus(t, e.as(c, "GET", "/status", nil), http.StatusOK)
	wantStatus(t, e.webLogin("admin", "secret-password", false), http.StatusOK)
}

func TestSetupOnlyOnce(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	bodies := make([]*httptest.ResponseRecorder, 2)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := map[string]string{"serverName": "Yomi", "username": "admin" + strconv.Itoa(i), "password": "secret-password"}
			w := e.do(e.h, "POST", "/admin/api/v1/setup", body, withRemote("192.168.4."+strconv.Itoa(i+1)+":1"))
			codes[i], bodies[i] = w.Code, w
		}()
	}
	wg.Wait()
	created, conflict := 0, 0
	for i, c := range codes {
		switch c {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflict++
			wantError(t, bodies[i], apierr.CodeAlreadySetUp)
		}
	}
	if created != 1 || conflict != 1 {
		t.Fatalf("codes = %v, want one 201 and one 409", codes)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d administrators", n)
	}
}

func TestAdminAPIRequiresAdmin(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for _, r := range [][2]string{{"GET", "/status"}, {"PUT", "/settings"}, {"GET", "/users"}} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], map[string]string{})
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, apierr.CodeAdminUnauthorized)
	}
	e.newUser("anna", 1, 0, true)
	c := e.webCookie("anna")
	for _, r := range [][2]string{{"GET", "/status"}, {"PUT", "/settings"}, {"GET", "/users"}} {
		w := e.as(c, r[0], r[1], map[string]string{})
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeAdminRequired)
	}
	s := e.adminSession(withCookie(c))
	if !s.SetUp || s.User == nil || s.User.Username != "anna" || s.User.IsAdmin {
		t.Fatalf("session = %+v", s)
	}
}

func TestMustChangeGates(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// A household manager too, so GET /web/household is open to it.
	if _, err := e.db.Exec(`UPDATE users SET can_manage = 1 WHERE username = 'admin'`); err != nil {
		t.Fatal(err)
	}
	var id int64
	e.db.QueryRow(`SELECT id FROM users WHERE username = 'admin'`).Scan(&id)
	temp, err := e.api.users.ResetPassword(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	w := e.webLogin("admin", temp, false)
	wantStatus(t, w, http.StatusOK)
	c := userCookieFrom(t, w)

	w = e.webDo("GET", "/me", nil, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	me := decodeBody[struct {
		User struct {
			IsAdmin            bool `json:"isAdmin"`
			MustChangePassword bool `json:"mustChangePassword"`
		} `json:"user"`
	}](t, w)
	if !me.User.IsAdmin || !me.User.MustChangePassword {
		t.Fatalf("me = %s", w.Body)
	}
	wantStatus(t, e.webDo("GET", "/server", nil, withCookie(c)), http.StatusOK)
	if s := e.adminSession(withCookie(c)); s.User == nil || !s.User.MustChangePassword {
		t.Fatalf("session = %+v", s)
	}
	blocked := func() {
		t.Helper()
		for _, w := range []*httptest.ResponseRecorder{
			e.webDo("GET", "/household", nil, withCookie(c)),
			e.webDo("GET", "/devices", nil, withCookie(c)),
			e.webDo("POST", "/me/confirm-password", map[string]string{"password": temp}, withCookie(c)),
			e.as(c, "GET", "/status", nil),
			e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c)),
		} {
			wantStatus(t, w, http.StatusForbidden)
			wantError(t, w, apierr.CodePasswordChangeRequired)
		}
	}
	blocked()

	w = e.webDo("PUT", "/me/password", map[string]string{"currentPassword": temp, "newPassword": "my-own-password"}, withCookie(c))
	wantStatus(t, w, http.StatusNoContent)
	wantStatus(t, e.webDo("GET", "/household", nil, withCookie(c)), http.StatusOK)
	wantStatus(t, e.as(c, "GET", "/status", nil), http.StatusOK)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusOK)

	// Signing out works while the change is pending.
	temp, err = e.api.users.ResetPassword(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	c = userCookieFrom(t, e.webLogin("admin", temp, false))
	blocked()
	wantStatus(t, e.webDo("POST", "/logout", nil, withCookie(c)), http.StatusNoContent)
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
}

func TestOldAdminRoutesGone(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for _, r := range [][2]string{
		{"POST", "/login"}, {"POST", "/logout"}, {"GET", "/me"}, {"PUT", "/me/password"},
		{"GET", "/me/sessions"}, {"GET", "/admins"}, {"POST", "/admins"},
	} {
		w := e.adminDo(r[0], r[1], map[string]string{})
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, apierr.CodeNotFound)
	}
}

// A household's users go with it, so the one with the last server
// administrators stays.
func TestDeleteHouseholdKeepsLastAdmin(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Flat")
	w := e.adminDo("DELETE", "/households/1", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeLastAdmin)
	// With an administrator elsewhere it can go.
	anna := e.newUser("anna", h2, 0, false)
	if err := e.api.users.SetAdmin(context.Background(), 1, anna.ID, true); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.adminDo("DELETE", "/households/1", nil), http.StatusNoContent)
	if n, err := e.api.users.CountAdmins(context.Background()); err != nil || n != 1 {
		t.Fatalf("admins = %d, %v", n, err)
	}
}

// A server upgraded from administrator accounts is set up again; when its
// household 1 is gone, the first administrator goes to the oldest one.
func TestSetupWithoutHouseholdOne(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Exec(`INSERT INTO households(id, name, created_at) VALUES(5, 'Flat', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`DELETE FROM households WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin()
	var hh int64
	if err := e.db.QueryRow(`SELECT household_id FROM users WHERE username = 'admin'`).Scan(&hh); err != nil || hh != 5 {
		t.Fatalf("household = %d, %v; want 5", hh, err)
	}
	wantStatus(t, e.adminDo("GET", "/status", nil), http.StatusOK)
}

func TestSetupDefaultServerName(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "POST", "/admin/api/v1/setup", map[string]string{"username": "admin", "password": "secret-password"})
	wantStatus(t, w, http.StatusCreated)
	var name string
	if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'server_name'`).Scan(&name); err != nil || name != "Yomi" {
		t.Fatalf("server name = %q, %v; want Yomi", name, err)
	}
}

func TestSetupRefusesBlankServerName(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "POST", "/admin/api/v1/setup", map[string]string{"serverName": " ", "username": "admin", "password": "secret-password"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_server_name")
}
