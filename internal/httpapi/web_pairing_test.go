package httpapi

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// pairFixture: household A with the profiles Tom (with a PIN) and Sanne,
// the household user u (ulla), the profile-only user p (piet, of Tom) and
// the manager m (mark); and household B.
type pairFixture struct {
	e          *env
	a, b       int64
	tom, sanne int64
	u, p, m    users.User
}

func newPairFixture(t *testing.T) *pairFixture {
	t.Helper()
	e := newEnv(t, withWebURL)
	f := &pairFixture{e: e, a: e.household("A"), b: e.household("B")}
	f.tom, f.sanne = e.profileIn("Tom", f.a), e.profileIn("Sanne", f.a)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(f.tom)+"/pin", map[string]string{"pin": "1234"}), http.StatusNoContent)
	f.u = e.newUser("ulla", f.a, 0, false)
	f.p = e.newUser("piet", f.a, f.tom, false)
	f.m = e.newUser("mark", f.a, 0, true)
	return f
}

// requestCode has the TV ask for a local pairing code.
func (e *env) requestCode() string {
	e.t.Helper()
	w := e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Living room"}, withRemote("10.9.9.9:1"))
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[map[string]string](e.t, w)["code"]
}

func (e *env) claim(c *http.Cookie, code string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.webDo("POST", "/devices/claim", map[string]string{"code": code}, withCookie(c))
}

// exchangeCode exchanges code as the TV; it returns the response.
func (e *env) exchangeCode(code string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": code, "deviceName": "Living room"}, withRemote("10.9.9.9:1"))
}

type pairedTV struct {
	token     string
	household int64
	locked    sql.NullInt64
	pairedBy  sql.NullInt64
}

// exchanged exchanges code (200 expected) and reads the new device.
func (e *env) exchanged(code string) pairedTV {
	e.t.Helper()
	w := e.exchangeCode(code)
	wantStatus(e.t, w, http.StatusOK)
	tv := pairedTV{token: decodeBody[map[string]string](e.t, w)["deviceToken"]}
	id, err := e.auth.AuthenticateToken(e.t.Context(), tv.token)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.QueryRow(`SELECT household_id, locked_profile_id, paired_by_user_id FROM devices WHERE id = ?`, id.DeviceID).
		Scan(&tv.household, &tv.locked, &tv.pairedBy); err != nil {
		e.t.Fatal(err)
	}
	return tv
}

func wantSource(t *testing.T, w *httptest.ResponseRecorder, source string) {
	t.Helper()
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]string](t, w)["source"]; got != source {
		t.Fatalf("source = %q, want %q", got, source)
	}
}

func TestUserClaimLocalCodeJoinsHousehold(t *testing.T) {
	f := newPairFixture(t)
	code := f.e.requestCode()
	wantSource(t, f.e.claim(f.e.confirmedCookie("ulla"), code), "local")
	tv := f.e.exchanged(code)
	if tv.household != f.a || tv.locked.Valid || tv.pairedBy.Int64 != f.u.ID {
		t.Fatalf("device = %+v, want household %d, unlocked, paired by %d", tv, f.a, f.u.ID)
	}
}

func TestProfileUserClaimLocksTV(t *testing.T) {
	f := newPairFixture(t)
	code := f.e.requestCode()
	wantSource(t, f.e.claim(f.e.webCookie("piet"), code), "local")
	tv := f.e.exchanged(code)
	if tv.household != f.a || tv.locked.Int64 != f.tom || tv.pairedBy.Int64 != f.p.ID {
		t.Fatalf("device = %+v, want household %d locked to %d", tv, f.a, f.tom)
	}
	w := f.e.do(f.e.tv, "GET", "/api/v1/server", nil, withBearer(tv.token))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[struct {
		Profiles []profileJSON `json:"profiles"`
	}](t, w).Profiles
	if len(got) != 1 || got[0].ID != f.tom || !got[0].HasPin {
		t.Fatalf("profiles = %+v, want only Tom (with PIN)", got)
	}
}

func TestUserClaimViaConnect(t *testing.T) {
	f := newPairFixture(t)
	f.e.connect.claimErr = nil
	wantSource(t, f.e.claim(f.e.webCookie("piet"), "k7m-q2f"), "connect")
	want := auth.PairingTarget{HouseholdID: f.a, ProfileID: f.tom, UserID: f.p.ID}
	if len(f.e.connect.targets) != 1 || f.e.connect.targets[0] != want {
		t.Fatalf("Connect got %+v, want %+v", f.e.connect.targets, want)
	}
}

func TestClaimNeedsNoPasswordConfirmation(t *testing.T) {
	f := newPairFixture(t)
	cu, cp := f.e.webCookie("ulla"), f.e.webCookie("piet")
	var n int
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE confirmed_until != 0`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d confirmed sessions, want none", n)
	}
	wantSource(t, f.e.claim(cu, f.e.requestCode()), "local")
	code := f.e.requestCode()
	wantSource(t, f.e.claim(cp, code), "local")
	if tv := f.e.exchanged(code); tv.locked.Int64 != f.tom {
		t.Fatalf("p's TV locked to %v, want Tom", tv.locked)
	}
}

func TestClaimSignedOut401(t *testing.T) {
	f := newPairFixture(t)
	w := f.e.webDo("POST", "/devices/claim", map[string]string{"code": f.e.requestCode()})
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "user_unauthorized")
}

func TestUserCannotReapproveLocalCode(t *testing.T) {
	f := newPairFixture(t)
	code := f.e.requestCode()
	wantStatus(t, f.e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": f.b}), http.StatusOK)
	w := f.e.claim(f.e.webCookie("ulla"), code)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "pairing_code_used")
	if len(f.e.connect.claimed) != 0 {
		t.Fatalf("Connect asked for %v", f.e.connect.claimed)
	}
	if tv := f.e.exchanged(code); tv.household != f.b || tv.pairedBy.Valid {
		t.Fatalf("device = %+v, want household B, paired by the admin", tv)
	}
}

func TestClaimUnknownCode404(t *testing.T) {
	f := newPairFixture(t)
	c := f.e.webCookie("ulla")
	f.e.connect.claimErr = connect.ErrCodeUnknown
	w := f.e.claim(c, "K7MQ2F")
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "pairing_code_unknown")
	w = f.e.claim(c, "K7MQ2")
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "pairing_code_unknown")
	if len(f.e.connect.claimed) != 1 {
		t.Fatalf("Connect asked for %v, want only the valid code", f.e.connect.claimed)
	}
}

func TestClaimWithoutConnect404(t *testing.T) {
	e := newEnv(t, withWebURL, func(c *Config) { c.Connect = nil })
	e.newUser("ulla", e.household("A"), 0, false)
	w := e.claim(e.webCookie("ulla"), "K7MQ2F")
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "pairing_code_unknown")
}

func TestClaimConnectErrors(t *testing.T) {
	f := newPairFixture(t)
	c := f.e.webCookie("ulla")
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{connect.ErrCodeExpired, http.StatusNotFound, "pairing_code_expired"},
		{connect.ErrCodeUsed, http.StatusConflict, "pairing_code_used"},
		{connect.ErrTooMany, http.StatusTooManyRequests, "rate_limited"},
		{connect.ErrNotRegistered, http.StatusServiceUnavailable, "connect_not_registered"},
		{connect.ErrNoAddress, http.StatusServiceUnavailable, "connect_no_address"},
	}
	for _, k := range cases {
		f.e.clock.add(time.Minute) // past the per-minute limit
		f.e.connect.claimErr = k.err
		w := f.e.claim(c, "K7MQ2F")
		wantStatus(t, w, k.status)
		wantError(t, w, k.code)
	}
}

func TestClaimRateLimitPerUser(t *testing.T) {
	f := newPairFixture(t)
	cu := f.e.webCookie("ulla")
	f.e.connect.claimErr = connect.ErrCodeUnknown
	for i := range 5 {
		if w := f.e.claim(cu, "K7MQ2F"); w.Code != http.StatusNotFound {
			t.Fatalf("claim %d: status %d (%s)", i+1, w.Code, w.Body)
		}
	}
	w := f.e.claim(cu, f.e.requestCode())
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
	wantSource(t, f.e.claim(f.e.webCookie("piet"), f.e.requestCode()), "local")
}

func TestClaimFailedLimitPerHour(t *testing.T) {
	f := newPairFixture(t)
	cu := f.e.webCookie("ulla")
	f.e.connect.claimErr = connect.ErrCodeUnknown
	for i := range 10 {
		if w := f.e.claim(cu, "K7MQ2F"); w.Code != http.StatusNotFound {
			t.Fatalf("claim %d: status %d (%s)", i+1, w.Code, w.Body)
		}
		if i%5 == 4 {
			f.e.clock.add(time.Minute)
		}
	}
	code := f.e.requestCode()
	w := f.e.claim(cu, code)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
	f.e.clock.add(time.Hour)
	wantSource(t, f.e.claim(cu, f.e.requestCode()), "local")
}

func TestClaimSuccessDoesNotCountAsFailure(t *testing.T) {
	f := newPairFixture(t)
	cu := f.e.webCookie("ulla")
	f.e.connect.claimErr = connect.ErrCodeUnknown
	for i := range 9 {
		if w := f.e.claim(cu, "K7MQ2F"); w.Code != http.StatusNotFound {
			t.Fatalf("claim %d: status %d (%s)", i+1, w.Code, w.Body)
		}
		if i%5 == 4 {
			f.e.clock.add(time.Minute)
		}
	}
	f.e.clock.add(time.Minute)
	// Successes and Connect being unreachable do not use up the failures.
	wantSource(t, f.e.claim(cu, f.e.requestCode()), "local")
	f.e.connect.claimErr = connect.ErrUnavailable
	wantStatus(t, f.e.claim(cu, "K7MQ2F"), http.StatusBadGateway)
	f.e.connect.claimErr = connect.ErrCodeUnknown
	wantStatus(t, f.e.claim(cu, "K7MQ2F"), http.StatusNotFound) // the 10th failure
	wantStatus(t, f.e.claim(cu, f.e.requestCode()), http.StatusTooManyRequests)
}

func TestClaimedCodeDiesWithUser(t *testing.T) {
	f := newPairFixture(t)
	code := f.e.requestCode()
	wantSource(t, f.e.claim(f.e.webCookie("piet"), code), "local")
	wantStatus(t, f.e.adminDo("DELETE", "/users/"+itoa(f.p.ID), nil), http.StatusNoContent)
	w := f.e.exchangeCode(code)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_pairing_code")
}

// A pending claim of a user whose household or profile changes dies (fix
// wave), whether the admin or a manager changes it: the TV can neither join
// the household they left nor end up unlocked (it was a profile-only claim).
func TestClaimDiesOnRebind(t *testing.T) {
	for _, c := range []struct {
		name   string
		rebind func(f *pairFixture) *httptest.ResponseRecorder
	}{
		{"admin moves household", func(f *pairFixture) *httptest.ResponseRecorder {
			return f.e.adminDo("PUT", "/users/"+itoa(f.p.ID), map[string]any{"householdId": f.b, "profileId": nil, "canManage": false})
		}},
		{"admin changes profile", func(f *pairFixture) *httptest.ResponseRecorder {
			return f.e.adminDo("PUT", "/users/"+itoa(f.p.ID), map[string]any{"householdId": f.a, "profileId": f.sanne, "canManage": false})
		}},
		{"manager changes profile", func(f *pairFixture) *httptest.ResponseRecorder {
			return f.e.webDo("PUT", "/household/users/"+itoa(f.p.ID), map[string]any{"profileId": nil}, withCookie(f.e.confirmedCookie("mark")))
		}},
	} {
		f := newPairFixture(t)
		code := f.e.requestCode()
		wantSource(t, f.e.claim(f.e.webCookie("piet"), code), "local")
		if w := c.rebind(f); w.Code/100 != 2 {
			t.Fatalf("%s: rebind status %d (%s)", c.name, w.Code, w.Body)
		}
		w := f.e.exchangeCode(code)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_pairing_code")
	}
}

func TestDevicePairedEventByUser(t *testing.T) {
	f := newPairFixture(t)
	code := f.e.requestCode()
	wantSource(t, f.e.claim(f.e.webCookie("ulla"), code), "local")
	f.e.exchanged(code)
	evs := f.e.eventList()
	if len(evs) == 0 || evs[0].Kind != "device_paired" || evs[0].Data["byUser"] != "ulla" {
		t.Fatalf("last event = %+v, want device_paired by ulla", evs[0])
	}
	// Paired by the administrator: no byUser.
	f.e.pairIn("Kitchen", f.b)
	if ev := f.e.eventsOf("device_paired")[0]; ev.Data["byUser"] != nil {
		t.Fatalf("admin pairing event = %+v, want no byUser", ev)
	}
}
