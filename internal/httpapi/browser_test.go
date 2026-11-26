package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/users"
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

// A browser device whose household or lock differs from its user's
// current binding (widened by hand, or a binding narrowed between the
// sign-in and the device's creation) is refused on the cookie path and
// removed.
func TestCookieRefusesBrowserDeviceWiderThanUser(t *testing.T) {
	for _, tc := range []struct {
		name, change string
	}{
		{"unlocked device", `UPDATE devices SET locked_profile_id = NULL WHERE user_id = ?`},
		{"moved device", `UPDATE devices SET household_id = (SELECT MAX(id) FROM households) WHERE user_id = ?`},
		{"user binding changed", `UPDATE users SET profile_id = NULL WHERE id = ?`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			hh := e.household("Home")
			e.household("Other")
			p := e.profileIn("Anna", hh)
			u := e.newUser("anna", hh, p, false)
			c := e.webCookie("anna")
			wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusOK)
			if _, err := e.db.Exec(tc.change, u.ID); err != nil {
				t.Fatal(err)
			}
			wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusUnauthorized)
			if devs := e.browserDevices(u.ID); len(devs) != 0 {
				t.Fatalf("devices = %+v, want the mismatching one removed", devs)
			}
		})
	}
}

// browserDeviceID signs username in and returns the id of the new browser
// device.
func (e *env) browserDeviceID(userID int64, username string) (int64, *http.Cookie) {
	e.t.Helper()
	before := map[int64]bool{}
	for _, d := range e.browserDevices(userID) {
		before[d.id] = true
	}
	c := e.webCookie(username)
	for _, d := range e.browserDevices(userID) {
		if !before[d.id] {
			return d.id, c
		}
	}
	e.t.Fatal("no new browser device")
	return 0, nil
}

func TestAdminDeviceRoutesSkipBrowsers(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	u := e.newUser("anna", hh, p, false)
	tv := e.deviceID(e.pairIn("TV", hh))
	dev, c := e.browserDeviceID(u.ID, "anna")
	if ds := e.devices(); len(ds) != 1 || ds[0].ID != tv {
		t.Fatalf("GET /devices = %+v, want only the TV", ds)
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/devices/" + itoa(dev), map[string]any{"lockedProfileId": nil}},
		{"PUT", "/devices/" + itoa(dev), map[string]any{"name": "x"}},
		{"DELETE", "/devices/" + itoa(dev), nil},
		{"GET", "/devices/" + itoa(dev) + "/failures", nil},
		{"DELETE", "/devices/" + itoa(dev) + "/failures", nil},
	} {
		w := e.adminDo(r.method, r.path, r.body)
		if r.method == "DELETE" && r.path == "/devices/"+itoa(dev) {
			// Deleting is idempotent (204) but must leave the browser alone.
			wantStatus(t, w, http.StatusNoContent)
			continue
		}
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, apierr.CodeDeviceNotFound)
	}
	if devs := e.browserDevices(u.ID); len(devs) != 1 || !devs[0].locked.Valid || devs[0].locked.Int64 != p || devs[0].name == "x" {
		t.Fatalf("browser device = %+v, want it unchanged", devs)
	}
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusOK)
	// Nor is it a device of the profile's dependents.
	w := e.adminDo("GET", "/profiles/"+itoa(p)+"/dependents", nil)
	wantStatus(t, w, http.StatusOK)
	if deps := decodeBody[struct {
		Devices []map[string]any `json:"devices"`
	}](t, w); len(deps.Devices) != 0 {
		t.Fatalf("dependent devices = %v, want none", deps.Devices)
	}
}

func TestHouseholdIgnoresBrowserDevices(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Other")
	u := e.newUser("anna", hh, 0, false)
	e.webCookie("anna")
	w := e.adminDo("GET", "/households", nil)
	wantStatus(t, w, http.StatusOK)
	for _, h := range decodeBody[[]householdResp](t, w) {
		if h.ID == hh && h.DeviceCount != 0 {
			t.Fatalf("deviceCount = %d, want 0 (browsers do not count)", h.DeviceCount)
		}
	}
	wantStatus(t, e.adminDo("DELETE", "/households/"+itoa(hh), nil), http.StatusNoContent)
	if devs := e.browserDevices(u.ID); len(devs) != 0 {
		t.Fatalf("devices = %+v, want the browsers gone with the household", devs)
	}
}

// browserPlay signs a whole-household user in, selects p with the cookie
// and starts a play of item with the profile session.
func (e *env) browserPlay(username string, p, item int64) playResp {
	e.t.Helper()
	c := e.webCookie(username)
	w := e.webSelect(c, p, "")
	wantStatus(e.t, w, http.StatusOK)
	return e.play(decodeBody[map[string]string](e.t, w)["sessionToken"], item, 0)
}

// Ending a user's access stops what their browsers are playing.
func TestEndingUserAccessStopsPlays(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(e *env, u users.User, other int64)
	}{
		{"delete user", func(e *env, u users.User, _ int64) {
			wantStatus(e.t, e.adminDo("DELETE", "/users/"+itoa(u.ID), nil), http.StatusNoContent)
		}},
		{"change binding", func(e *env, u users.User, other int64) {
			wantStatus(e.t, e.adminDo("PUT", "/users/"+itoa(u.ID), map[string]any{"householdId": other, "profileId": nil, "canManage": false}), http.StatusOK)
		}},
		{"sign out everywhere", func(e *env, u users.User, _ int64) {
			wantStatus(e.t, e.adminDo("DELETE", "/users/"+itoa(u.ID)+"/sessions", nil), http.StatusNoContent)
		}},
		{"password link", func(e *env, u users.User, _ int64) {
			tok, _, err := e.api.users.CreatePasswordLink(context.Background(), u.ID)
			if err != nil {
				e.t.Fatal(err)
			}
			wantStatus(e.t, e.webDo("POST", "/password-links/"+tok, map[string]string{"password": "a-new-password"}), http.StatusOK)
		}},
		{"delete profile of the user", func(e *env, u users.User, _ int64) {
			var p int64
			e.db.QueryRow(`SELECT id FROM profiles WHERE name = 'Bram'`).Scan(&p)
			wantStatus(e.t, e.adminDo("DELETE", "/profiles/"+itoa(p), nil), http.StatusNoContent)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			hh := e.household("Home")
			other := e.household("Other")
			p := e.profileIn("Anna", hh)
			bram := e.profileIn("Bram", hh)
			item, _ := e.movie("Alpha", probeH264, "")
			u := e.newUser("anna", hh, 0, false)
			if tc.name == "delete profile of the user" {
				u = e.newUser("bram", hh, bram, false)
				p = bram
			}
			pl := e.browserPlay(u.Username, p, item)
			e.player.stopped = nil
			tc.end(e, u, other)
			if len(e.player.stopped) != 1 || e.player.stopped[0] != pl.SessionID {
				t.Fatalf("stopped = %v, want [%s]", e.player.stopped, pl.SessionID)
			}
		})
	}
}

// webProfileSession signs username in (stay: "stay signed in") and
// returns the cookie and a profile session of p.
func (e *env) webProfileSession(username string, p int64, stay bool) (*http.Cookie, string) {
	e.t.Helper()
	w := e.webLogin(username, userPassword, stay)
	wantStatus(e.t, w, http.StatusOK)
	c := userCookieFrom(e.t, w)
	w = e.webSelect(c, p, "")
	wantStatus(e.t, w, http.StatusOK)
	return c, decodeBody[map[string]string](e.t, w)["sessionToken"]
}

// A browser that only uses its profile session (browsing, playing) keeps
// its user session alive.
func TestProfileSessionKeepsUserSessionAlive(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profileIn("Anna", hh)
	e.newUser("anna", hh, 0, false)
	c, ses := e.webProfileSession("anna", p, false)
	for i := 0; i < 3; i++ {
		e.clock.add(users.IdleTTL - time.Hour)
		wantStatus(t, e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusOK)
		e.auth.WaitTouches()
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusOK)
}

// A profile session of a browser lives no longer than its user session:
// when that is gone the profile session is refused and the browser device
// removed (stopping its plays).
func TestProfileSessionEndsWithUserSession(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		stay         bool
	}{
		{"idle user session", `UPDATE user_sessions SET last_seen_at = last_seen_at - 13*3600 WHERE user_id = ?`, false},
		{"stay-signed-in session past 30 days", `UPDATE user_sessions SET created_at = created_at - 31*86400 WHERE user_id = ?`, true},
		{"user session deleted", `DELETE FROM user_sessions WHERE user_id = ?`, false},
		{"unlocked browser device", `UPDATE devices SET locked_profile_id = NULL WHERE user_id = ?`, false},
		{"user binding changed", `UPDATE users SET profile_id = NULL WHERE id = ?`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			hh := e.household("Home")
			p := e.profileIn("Anna", hh)
			item, _ := e.movie("Alpha", probeH264, "")
			u := e.newUser("anna", hh, p, false)
			_, ses := e.webProfileSession("anna", p, tc.stay)
			pl := e.play(ses, item, 0)
			e.player.stopped = nil
			if _, err := e.db.Exec(tc.change, u.ID); err != nil {
				t.Fatal(err)
			}
			wantStatus(t, e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(ses)), http.StatusUnauthorized)
			if devs := e.browserDevices(u.ID); len(devs) != 0 {
				t.Fatalf("devices = %+v, want the browser removed", devs)
			}
			if len(e.player.stopped) != 1 || e.player.stopped[0] != pl.SessionID {
				t.Fatalf("stopped = %v, want [%s]", e.player.stopped, pl.SessionID)
			}
		})
	}
}

func TestCookieTouchesBrowserDevice(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	e.clock.add(5 * time.Minute)
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withCookie(c)), http.StatusOK)
	e.auth.WaitTouches()
	var seen int64
	if err := e.db.QueryRow(`SELECT last_seen FROM devices WHERE user_id = ?`, u.ID).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen != e.clock.now().Unix() {
		t.Fatalf("last_seen = %d, want %d", seen, e.clock.now().Unix())
	}
}

type pairedDeviceResp struct {
	ID              int64  `json:"id"`
	LockedProfileID *int64 `json:"lockedProfileId"`
	PairedBy        *struct {
		UserID   int64   `json:"userId"`
		Username *string `json:"username"`
	} `json:"pairedBy"`
}

func (e *env) pairedDevices() []pairedDeviceResp {
	e.t.Helper()
	w := e.adminDo("GET", "/devices", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[[]pairedDeviceResp](e.t, w)
}

func TestClaimWithProfileLock(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	other := e.household("Other")
	p := e.profileIn("Anna", hh)
	foreign := e.profileIn("Grandma", other)

	w := e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "TV"}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, 200)
	code := decodeBody[map[string]string](t, w)["code"]
	for _, bad := range []int64{foreign, 9999} {
		w = e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": hh, "lockedProfileId": bad})
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, apierr.CodeProfileNotFound)
	}
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": hh, "lockedProfileId": p}), http.StatusOK)
	w = e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": code}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, http.StatusOK)
	tok := decodeBody[map[string]string](t, w)["deviceToken"]

	// Through Yomi Connect too.
	e.connect.claimErr = nil
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]any{"code": "K7P4QX", "householdId": hh, "lockedProfileId": p}), http.StatusOK)
	if n := len(e.connect.targets); n != 1 || e.connect.targets[0].ProfileID != p {
		t.Fatalf("Connect.Claim targets = %+v", e.connect.targets)
	}
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": "K7P4QX"}, withRemote("10.9.9.9:1")), http.StatusOK)

	ds := e.pairedDevices()
	if len(ds) != 2 {
		t.Fatalf("devices = %+v", ds)
	}
	for _, d := range ds {
		if d.LockedProfileID == nil || *d.LockedProfileID != p || d.PairedBy != nil {
			t.Fatalf("device = %+v, want locked to %d and paired by an administrator", d, p)
		}
	}
	// The TV sees and selects only that profile.
	e.profileIn("Bram", hh)
	w = e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok))
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct {
		Profiles []struct{ ID int64 } `json:"profiles"`
	}](t, w).Profiles; len(got) != 1 || got[0].ID != p {
		t.Fatalf("profiles = %+v, want only %d", got, p)
	}
}

func TestDevicesShowWhoPaired(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	tv := e.deviceID(e.pairIn("TV", hh))
	if _, err := e.db.Exec(`UPDATE devices SET paired_by_user_id = ? WHERE id = ?`, u.ID, tv); err != nil {
		t.Fatal(err)
	}
	ds := e.pairedDevices()
	if len(ds) != 1 || ds[0].PairedBy == nil || ds[0].PairedBy.UserID != u.ID || ds[0].PairedBy.Username == nil || *ds[0].PairedBy.Username != "anna" {
		t.Fatalf("devices = %+v, want paired by anna", ds)
	}
	// After the user is removed the TV still shows it was a user.
	wantStatus(t, e.adminDo("DELETE", "/users/"+itoa(u.ID), nil), http.StatusNoContent)
	ds = e.pairedDevices()
	if len(ds) != 1 || ds[0].PairedBy == nil || ds[0].PairedBy.UserID != u.ID || ds[0].PairedBy.Username != nil {
		t.Fatalf("devices = %+v, want paired by a removed user", ds)
	}
}
