package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func do(t *testing.T, h http.Handler, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/x", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func expect401(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s: status %d", what, w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" || body["code"] != "unauthorized" {
		t.Fatalf("%s: body %q", what, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("%s: content-type %q", what, ct)
	}
}

func TestRequireDevice(t *testing.T) {
	s, d, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	sess, _ := s.SelectProfile(t.Context(), dev, addProfile(t, d, "A"), "")
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dv, ok := DeviceFromContext(r.Context())
		if !ok {
			t.Error("no device in context")
		}
		fmt.Fprint(w, dv.ID, dv.Name)
	}))
	if w := do(t, h, tok); w.Code != 200 || w.Body.String() != fmt.Sprint(dev, "tv") {
		t.Fatalf("valid token: %d %q", w.Code, w.Body.String())
	}
	expect401(t, do(t, h, ""), "no token")
	expect401(t, do(t, h, "yd_nonsense"), "unknown token")
	expect401(t, do(t, h, sess), "session token as device token")
}

func TestRequireSession(t *testing.T) {
	s, d, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	sess, _ := s.SelectProfile(t.Context(), dev, p, "")
	h := s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dv, ok1 := DeviceFromContext(r.Context())
		pr, ok2 := ProfileFromContext(r.Context())
		if !ok1 || !ok2 {
			t.Error("device or profile missing")
		}
		fmt.Fprint(w, dv.ID, pr.ID, pr.Name)
	}))
	if w := do(t, h, sess); w.Code != 200 || w.Body.String() != fmt.Sprint(dev, p, "A") {
		t.Fatalf("valid session: %d %q", w.Code, w.Body.String())
	}
	expect401(t, do(t, h, tok), "device token as session token")
	expect401(t, do(t, h, "ys_nonsense"), "unknown session")
	r := httptest.NewRequest("GET", "/x", nil)
	r.Header.Set("Authorization", "Basic "+sess)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	expect401(t, w, "no Bearer")
}

// A session token of profile A gives no access to the progress of B: the
// profile comes only from the token, never from the request.
func TestSessionOfAOnlySeesProgressOfA(t *testing.T) {
	s, d, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	a := addProfile(t, d, "A")
	b := addProfile(t, d, "B")
	s.SetPIN(t.Context(), b, "9999")
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'movie',1,'F')`,
	}
	for _, q := range stmts {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	d.Exec(`INSERT INTO progress(profile_id,item_id,position_s) VALUES(?,1,11)`, a)
	d.Exec(`INSERT INTO progress(profile_id,item_id,position_s) VALUES(?,1,22)`, b)
	sessA, err := s.SelectProfile(t.Context(), dev, a, "")
	if err != nil {
		t.Fatal(err)
	}
	h := s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pr, _ := ProfileFromContext(r.Context())
		var pos float64
		d.QueryRow(`SELECT position_s FROM progress WHERE profile_id=? AND item_id=1`, pr.ID).Scan(&pos)
		fmt.Fprint(w, pos)
	}))
	r := httptest.NewRequest("GET", fmt.Sprintf("/x?profileId=%d", b), nil)
	r.Header.Set("Authorization", "Bearer "+sessA)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "11" {
		t.Fatalf("session A sees %q (status %d), want progress of A", w.Body.String(), w.Code)
	}
	// A session for B cannot be had without the PIN.
	if _, err := s.SelectProfile(t.Context(), dev, b, ""); err == nil {
		t.Fatal("profile B selected without PIN")
	}
}

func TestAuthenticateTokenDeviceToken(t *testing.T) {
	s, _, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	id, err := s.AuthenticateToken(t.Context(), tok)
	if err != nil || id.DeviceID != dev || id.ProfileID != 0 {
		t.Fatalf("%+v %v", id, err)
	}
	for _, bad := range []string{"", "yd_", "ys_", "xx_abc", tok + "x"} {
		if _, err := s.AuthenticateToken(t.Context(), bad); err == nil {
			t.Errorf("token %q accepted", bad)
		}
	}
}

func TestSessionExpiresWhenIdle(t *testing.T) {
	s, d, c := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	h := s.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	// Used regularly: it stays valid well past the idle limit.
	sess, _ := s.SelectProfile(t.Context(), dev, p, "")
	for range 3 {
		c.add(sessionIdle - time.Hour)
		if w := do(t, h, sess); w.Code != 200 {
			t.Fatalf("used session: status %d", w.Code)
		}
		s.WaitTouches()
	}

	// Unused for longer than the idle limit: refused.
	c.add(sessionIdle + time.Minute)
	expect401(t, do(t, h, sess), "idle session")
	if _, err := s.AuthenticateToken(t.Context(), sess); err == nil {
		t.Fatal("AuthenticateToken accepted an idle session")
	}

	// A new selection purges expired rows.
	if _, err := s.SelectProfile(t.Context(), dev, p, ""); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM session_tokens`).Scan(&n)
	if n != 1 {
		t.Fatalf("session rows after purge: %d, want 1", n)
	}
}

// A TV's device token stops working after tvIdle unused; used now and
// then it stays valid.
func TestTVTokenExpiresWhenIdle(t *testing.T) {
	s, _, c := newTest(t)
	tok, _ := pairDevice(t, s, "tv")
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for range 3 {
		c.add(tvIdle - 24*time.Hour)
		if w := do(t, h, tok); w.Code != 200 {
			t.Fatalf("used token: status %d", w.Code)
		}
		s.WaitTouches()
	}
	c.add(tvIdle + time.Minute)
	expect401(t, do(t, h, tok), "idle TV token")
}

func TestRequireDeviceCookie(t *testing.T) {
	s, _, _ := newTest(t)
	tok, dev := pairDevice(t, s, "tv")
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dv, _ := DeviceFromContext(r.Context())
		fmt.Fprint(w, dv.ID)
	}))
	req := func(method, bearer, cookie, contentType string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/x", nil)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: SecureUserCookie, Value: cookie})
		}
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Without a lookup a cookie gives nothing.
	expect401(t, req("GET", "", "yu_good", ""), "cookie without lookup")

	s.SetCookieLookup(func(ctx context.Context, token string) (Device, error) {
		if token != "yu_good" {
			return Device{}, ErrInvalidToken
		}
		return Device{ID: 4242, Kind: "browser"}, nil
	})
	if w := req("GET", "", "yu_good", ""); w.Code != 200 || w.Body.String() != "4242" {
		t.Fatalf("valid cookie: %d %q", w.Code, w.Body)
	}
	expect401(t, req("GET", "", "yu_bad", ""), "unknown cookie")
	// A bearer token wins, also when it is invalid.
	if w := req("GET", tok, "yu_good", ""); w.Code != 200 || w.Body.String() != fmt.Sprint(dev) {
		t.Fatalf("bearer and cookie: %d %q", w.Code, w.Body)
	}
	expect401(t, req("GET", "yd_nonsense", "yu_good", ""), "invalid bearer with a valid cookie")
	// A changing cookie request must be JSON; a bearer one need not be.
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		if w := req("POST", "", "yu_good", ct); w.Code != http.StatusUnsupportedMediaType || !strings.Contains(w.Body.String(), `"json_required"`) {
			t.Fatalf("cookie POST with %q: %d %s", ct, w.Code, w.Body)
		}
	}
	if w := req("POST", "", "yu_good", "application/json; charset=utf-8"); w.Code != 200 {
		t.Fatalf("cookie POST with JSON: %d %s", w.Code, w.Body)
	}
	if w := req("HEAD", "", "yu_good", ""); w.Code != 200 {
		t.Fatalf("cookie HEAD: %d", w.Code)
	}
	if w := req("POST", tok, "", ""); w.Code != 200 {
		t.Fatalf("bearer POST without a type: %d", w.Code)
	}
}

// SetCookieName picks the user cookie per request: only that name counts.
func TestSetCookieName(t *testing.T) {
	s, _, _ := newTest(t)
	s.SetCookieLookup(func(ctx context.Context, token string) (Device, error) {
		return Device{ID: 7, Kind: "browser"}, nil
	})
	s.SetCookieName(func(r *http.Request) string {
		if r.TLS != nil {
			return SecureUserCookie
		}
		return PlainUserCookie
	})
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, tc := range []struct {
		name string
		tls  bool
		want int
	}{
		{PlainUserCookie, false, 200},
		{SecureUserCookie, false, 401},
		{SecureUserCookie, true, 200},
		{PlainUserCookie, true, 401},
	} {
		r := httptest.NewRequest("GET", "/x", nil)
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		r.AddCookie(&http.Cookie{Name: tc.name, Value: "yu_x"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s (tls %v): %d, want %d", tc.name, tc.tls, w.Code, tc.want)
		}
	}
}

func TestUserCookieValue(t *testing.T) {
	r := httptest.NewRequest("GET", "/x", nil)
	r.AddCookie(&http.Cookie{Name: PlainUserCookie, Value: "yu_a"})
	if v, ok := UserCookieValue(r, PlainUserCookie); !ok || v != "yu_a" {
		t.Fatalf("plain: %q %v", v, ok)
	}
	if _, ok := UserCookieValue(r, SecureUserCookie); ok {
		t.Fatal("the other name counted")
	}
	r.AddCookie(&http.Cookie{Name: PlainUserCookie, Value: "yu_b"})
	if _, ok := UserCookieValue(r, PlainUserCookie); ok {
		t.Fatal("two cookies of one name counted")
	}
}

// A browser's profile session needs a live user session on that device
// for a user whose binding matches the device; it refreshes that session.
func TestBrowserSessionNeedsUserSession(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	p := addProfile(t, d, "A")
	dev := addBrowser(t, d, 0)
	if _, err := d.Exec(`INSERT INTO user_sessions(token_hash, user_id, device_id, created_at, last_seen_at)
		SELECT 'h', user_id, id, ?, ? FROM devices WHERE id = ?`, c.now().Unix(), c.now().Unix(), dev); err != nil {
		t.Fatal(err)
	}
	tok, err := s.SelectProfile(ctx, dev, p, "")
	if err != nil {
		t.Fatal(err)
	}
	c.add(time.Hour)
	if _, err := s.AuthenticateToken(ctx, tok); err != nil {
		t.Fatalf("with a live user session: %v", err)
	}
	s.WaitTouches()
	var seen int64
	d.QueryRow(`SELECT last_seen_at FROM user_sessions WHERE device_id = ?`, dev).Scan(&seen)
	if seen != c.now().Unix() {
		t.Fatalf("user session last_seen_at = %d, want %d", seen, c.now().Unix())
	}
	if _, err := d.Exec(`DELETE FROM user_sessions`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("without a user session: %v", err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM devices WHERE id = ?`, dev).Scan(&n)
	if n != 0 {
		t.Fatal("browser device without a user session must be removed")
	}
}

// A yu_ bearer goes to the user bearer lookup only, never to the cookie
// lookup, and wins over a cookie.
func TestRequireDeviceUserBearer(t *testing.T) {
	s, _, _ := newTest(t)
	s.SetCookieLookup(func(ctx context.Context, token string) (Device, error) {
		return Device{ID: 1, Kind: "browser"}, nil
	})
	h := s.RequireDevice(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, _ := DeviceFromContext(r.Context())
		fmt.Fprint(w, d.ID)
	}))
	req := func(cookie bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer yu_app")
		if cookie {
			r.AddCookie(&http.Cookie{Name: SecureUserCookie, Value: "yu_web"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req(true); w.Code != http.StatusUnauthorized {
		t.Fatalf("yu_ bearer without a bearer lookup: %d %s", w.Code, w.Body)
	}
	s.SetUserBearerLookup(func(ctx context.Context, token string) (Device, error) {
		if token != "yu_app" {
			return Device{}, ErrInvalidToken
		}
		return Device{ID: 2, Kind: "browser"}, nil
	})
	if w := req(true); w.Code != 200 || w.Body.String() != "2" {
		t.Fatalf("yu_ bearer with a cookie: %d %q", w.Code, w.Body)
	}
}
