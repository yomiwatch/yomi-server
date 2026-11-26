package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type testWebDevice struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Kind            string  `json:"kind"`
	LockedProfileID *int64  `json:"lockedProfileId"`
	Current         bool    `json:"current"`
	Username        *string `json:"username"`
	CanRemove       bool    `json:"canRemove"`
	CanLock         bool    `json:"canLock"`
}

func (e *env) mustExec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) listWebDevices(ck *http.Cookie) []testWebDevice {
	e.t.Helper()
	w := e.webDo("GET", "/devices", nil, withCookie(ck))
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[struct {
		Devices []testWebDevice `json:"devices"`
	}](e.t, w).Devices
}

func (e *env) tvIn(name string, household int64) int64 {
	e.t.Helper()
	return e.deviceID(e.pairIn(name, household))
}

func TestWebServerNamePublic(t *testing.T) {
	e := newEnv(t)
	w := e.webDo("GET", "/server", nil)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]string](t, w)["name"]; got != e.api.serverName(t.Context()) || got == "" {
		t.Fatalf("name = %q", got)
	}
}

func (e *env) changePassword(c *http.Cookie, current, next string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.webDo("PUT", "/me/password", map[string]string{"currentPassword": current, "newPassword": next}, withCookie(c))
}

func TestChangeOwnPasswordRevokesOthers(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, true)
	a, b := e.webCookie("anna"), e.webCookie("anna")
	wantStatus(t, e.changePassword(a, userPassword, "another-long-password"), http.StatusNoContent)
	w := e.webDo("GET", "/me", nil, withCookie(b))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "user_unauthorized")
	if n := len(e.browserDevices(u.ID)); n != 1 {
		t.Fatalf("browser devices = %d, want only the current one", n)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(a)), http.StatusOK)
}

func TestChangeOwnPasswordWrongCurrent401(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, true)
	c := e.webCookie("anna")
	w := e.changePassword(c, "not-the-password", "another-long-password")
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "invalid_credentials")
}

func TestChangeOwnPasswordRateLimited(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, true)
	c := e.webCookie("anna")
	for i := 0; i < 5; i++ {
		wantStatus(t, e.changePassword(c, "not-the-password", "another-long-password"), http.StatusUnauthorized)
	}
	w := e.changePassword(c, userPassword, "another-long-password")
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
}

func TestProfileUserCanChangeOwnPassword(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profile("Kid")
	e.mustExec(`UPDATE profiles SET household_id = ? WHERE id = ?`, hh, p)
	e.newUser("kid", hh, p, false)
	c := e.webCookie("kid")
	wantStatus(t, e.changePassword(c, userPassword, "another-long-password"), http.StatusNoContent)
}

func TestDevicesNonManagerSeesOwnBrowsersOnly(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("boss", hh, 0, true)
	e.newUser("anna", hh, 0, false)
	e.tvIn("TV", hh)
	e.webCookie("boss")
	c := e.webCookie("anna")
	ds := e.listWebDevices(c)
	if len(ds) != 1 || ds[0].Kind != "browser" || !ds[0].Current || !ds[0].CanRemove || ds[0].CanLock ||
		ds[0].Username == nil || *ds[0].Username != "anna" {
		t.Fatalf("devices = %+v", ds)
	}
}

func TestDevicesManagerSeesHouseholdOnly(t *testing.T) {
	e := newEnv(t)
	hh, other := e.household("Home"), e.household("Other")
	e.newUser("boss", hh, 0, true)
	e.newUser("anna", hh, 0, false)
	e.newUser("zed", other, 0, true)
	tv := e.tvIn("TV", hh)
	e.tvIn("Their TV", other)
	e.webCookie("anna")
	e.webCookie("zed")
	c := e.webCookie("boss")
	ds := e.listWebDevices(c)
	if len(ds) != 3 {
		t.Fatalf("devices = %+v, want TV and two browsers of the household", ds)
	}
	for _, d := range ds {
		switch d.Kind {
		case "tv":
			if d.ID != tv || d.Username != nil || !d.CanLock || !d.CanRemove || d.Current {
				t.Fatalf("tv = %+v", d)
			}
		case "browser":
			if d.Username == nil || (*d.Username == "boss") != d.Current || !d.CanRemove {
				t.Fatalf("browser = %+v", d)
			}
		}
	}
}

func TestRemoveDeviceOtherHousehold404(t *testing.T) {
	e := newEnv(t)
	hh, other := e.household("Home"), e.household("Other")
	e.newUser("boss", hh, 0, true)
	theirs := e.tvIn("Their TV", other)
	c := e.webCookie("boss")
	w := e.webDo("DELETE", "/devices/"+itoa(theirs), nil, withCookie(c))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "device_not_found")
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM devices WHERE id = ?`, theirs).Scan(&n)
	if n != 1 {
		t.Fatal("their TV was removed")
	}
}

func TestManagerCanRemoveTVAndOthersBrowser(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("boss", hh, 0, true)
	anna := e.newUser("anna", hh, 0, false)
	tv := e.tvIn("TV", hh)
	e.webCookie("anna")
	c := e.confirmedCookie("boss")
	wantStatus(t, e.webDo("DELETE", "/devices/"+itoa(tv), nil, withCookie(c)), http.StatusNoContent)
	bs := e.browserDevices(anna.ID)
	wantStatus(t, e.webDo("DELETE", "/devices/"+itoa(bs[0].id), nil, withCookie(c)), http.StatusNoContent)
	if n := len(e.browserDevices(anna.ID)); n != 0 {
		t.Fatalf("anna's browsers = %d", n)
	}
}

func TestNonManagerCannotRemoveTV404(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	tv := e.tvIn("TV", hh)
	c := e.webCookie("anna")
	w := e.webDo("DELETE", "/devices/"+itoa(tv), nil, withCookie(c))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "device_not_found")
}

func TestManagerCannotRemoveOtherManagersBrowser403(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("boss", hh, 0, true)
	two := e.newUser("two", hh, 0, true)
	e.webCookie("two")
	c := e.webCookie("boss")
	w := e.webDo("DELETE", "/devices/"+itoa(e.browserDevices(two.ID)[0].id), nil, withCookie(c))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "user_is_manager")
}

func TestRemoveCurrentBrowserLogsOut(t *testing.T) {
	e := newEnv(t)
	u := e.newUser("anna", e.household("Home"), 0, false)
	c := e.webCookie("anna")
	w := e.webDo("DELETE", "/devices/"+itoa(e.browserDevices(u.ID)[0].id), nil, withCookie(c))
	wantStatus(t, w, http.StatusNoContent)
	if cl := userCookieFrom(t, w); cl.MaxAge >= 0 || cl.Value != "" {
		t.Fatalf("cookie not cleared: %+v", cl)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
}

func TestLockDeviceByManager(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	p := e.profile("Kid")
	e.mustExec(`UPDATE profiles SET household_id = ? WHERE id = ?`, hh, p)
	e.newUser("boss", hh, 0, true)
	tv := e.tvIn("TV", hh)
	c := e.confirmedCookie("boss")
	wantStatus(t, e.webDo("PUT", "/devices/"+itoa(tv), map[string]any{"lockedProfileId": p}, withCookie(c)), http.StatusNoContent)
	for _, d := range e.listWebDevices(c) {
		if d.ID == tv && (d.LockedProfileID == nil || *d.LockedProfileID != p) {
			t.Fatalf("tv = %+v, want locked to %d", d, p)
		}
	}
	wantStatus(t, e.webDo("PUT", "/devices/"+itoa(tv), map[string]any{"lockedProfileId": nil}, withCookie(c)), http.StatusNoContent)
	for _, d := range e.listWebDevices(c) {
		if d.ID == tv && d.LockedProfileID != nil {
			t.Fatalf("tv = %+v, want unlocked", d)
		}
	}
}

func TestLockDeviceNonManager403(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	tv := e.tvIn("TV", hh)
	c := e.webCookie("anna")
	w := e.webDo("PUT", "/devices/"+itoa(tv), map[string]any{"lockedProfileId": nil}, withCookie(c))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "not_household_manager")
}

func TestLockDeviceProfileOtherHousehold404(t *testing.T) {
	e := newEnv(t)
	hh, other := e.household("Home"), e.household("Other")
	p := e.profile("Theirs")
	e.mustExec(`UPDATE profiles SET household_id = ? WHERE id = ?`, other, p)
	e.newUser("boss", hh, 0, true)
	tv := e.tvIn("TV", hh)
	c := e.confirmedCookie("boss")
	w := e.webDo("PUT", "/devices/"+itoa(tv), map[string]any{"lockedProfileId": p}, withCookie(c))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
}
