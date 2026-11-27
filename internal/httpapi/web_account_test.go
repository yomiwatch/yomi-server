package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

type testWebDevice struct {
	ID                int64   `json:"id"`
	Name              string  `json:"name"`
	Kind              string  `json:"kind"`
	LockedProfileID   *int64  `json:"lockedProfileId"`
	LockedProfileName *string `json:"lockedProfileName"`
	Current           bool    `json:"current"`
	Username          *string `json:"username"`
	CanRemove         bool    `json:"canRemove"`
	CanLock           bool    `json:"canLock"`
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

// TestWebServerRememberURL: only Connect mode gets a remember URL. Connect
// accepts a custom URL only after its proof and never knows IP or .local
// origins, so custom and unset mode get "" (no 400 page after sign-in).
func TestWebServerRememberURL(t *testing.T) {
	for _, c := range []struct {
		name      string
		mode      string
		custom    string
		noConnect bool
		want      string
	}{
		{name: "connect", mode: AddressConnect, want: "https://connect.yomi.watch/remember"},
		{name: "custom", mode: AddressCustom, custom: "https://yomi.example.com", want: ""},
		{name: "unset", mode: AddressUnset, want: ""},
		{name: "no connect", noConnect: true, want: ""},
	} {
		e := newEnv(t, func(cfg *Config) {
			cfg.ConnectURL = "https://connect.yomi.watch/"
			if c.mode != "" {
				cfg.AddressMode, cfg.CustomURL = c.mode, c.custom
			}
			if c.noConnect {
				cfg.Connect = nil
			}
		})
		opts := []reqOpt{withTLS}
		if c.custom != "" {
			opts = append(opts, withHost("yomi.example.com"))
		}
		w := e.webDo("GET", "/server", nil, opts...)
		wantStatus(t, w, http.StatusOK)
		got := decodeBody[map[string]string](t, w)
		if got["rememberUrl"] != c.want || got["name"] == "" {
			t.Fatalf("%s: server = %v, want rememberUrl %q", c.name, got, c.want)
		}
	}
}

// tvPairedBy pairs a TV into household as if user paired it (paired_by_user_id).
func (e *env) tvPairedBy(name string, household, user int64) int64 {
	e.t.Helper()
	id := e.tvIn(name, household)
	e.mustExec(`UPDATE devices SET paired_by_user_id = ? WHERE id = ?`, user, id)
	return id
}

func (e *env) deviceExists(id int64) bool {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM devices WHERE id = ?`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n == 1
}

func TestDevicesNonManagerSeesTVsTheyPaired(t *testing.T) {
	f := newPairFixture(t)
	tv1 := f.e.tvPairedBy("TV1", f.a, f.u.ID)
	tv2 := f.e.tvIn("TV2", f.a)
	ds := f.e.listWebDevices(f.e.webCookie("ulla"))
	var browser, tv bool
	for _, d := range ds {
		switch {
		case d.Kind == "browser" && d.Current && d.Username != nil && *d.Username == "ulla":
			browser = true
		case d.ID == tv1:
			if !d.CanRemove || d.CanLock || d.Kind != "tv" {
				t.Fatalf("tv1 = %+v, want canRemove and not canLock", d)
			}
			tv = true
		case d.ID == tv2:
			t.Fatalf("lists TV2, paired by the admin: %+v", ds)
		default:
			t.Fatalf("unexpected device %+v", d)
		}
	}
	if !browser || !tv || len(ds) != 2 {
		t.Fatalf("devices = %+v, want own browser and TV1", ds)
	}
}

func TestUserUnpairsOwnTVWithoutPassword(t *testing.T) {
	f := newPairFixture(t)
	tok := f.e.pairIn("TV1", f.a)
	tv1 := f.e.deviceID(tok)
	f.e.mustExec(`UPDATE devices SET paired_by_user_id = ? WHERE id = ?`, f.u.ID, tv1)
	c := f.e.webCookie("ulla") // not confirmed
	wantStatus(t, f.e.webDo("DELETE", "/devices/"+itoa(tv1), nil, withCookie(c)), http.StatusNoContent)
	wantStatus(t, f.e.do(f.e.h, "GET", "/api/v1/server", nil, withBearer(tok)), http.StatusUnauthorized)
	if ev := f.e.eventsOf("device_removed"); len(ev) != 1 || ev[0].Data["name"] != "TV1" || ev[0].Data["byUser"] != "ulla" {
		t.Fatalf("events = %+v", ev)
	}
}

func TestUserCannotUnpairOthersTV(t *testing.T) {
	f := newPairFixture(t)
	olga := f.e.newUser("olga", f.a, 0, false)
	tvs := []int64{
		f.e.tvPairedBy("Olga's TV", f.a, olga.ID),
		f.e.tvPairedBy("Mark's TV", f.a, f.m.ID),
		f.e.tvIn("Admin's TV", f.a),
	}
	c := f.e.confirmedCookie("ulla")
	for _, id := range tvs {
		w := f.e.webDo("DELETE", "/devices/"+itoa(id), nil, withCookie(c))
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "device_not_found")
		if !f.e.deviceExists(id) {
			t.Fatalf("TV %d was removed", id)
		}
	}
}

func TestUserOwnTVInOtherHousehold404(t *testing.T) {
	f := newPairFixture(t)
	tv1 := f.e.tvPairedBy("TV1", f.a, f.u.ID)
	wantStatus(t, f.e.adminDo("PUT", "/devices/"+itoa(tv1), map[string]any{"householdId": f.b}), http.StatusOK)
	c := f.e.webCookie("ulla")
	w := f.e.webDo("DELETE", "/devices/"+itoa(tv1), nil, withCookie(c))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "device_not_found")
	if !f.e.deviceExists(tv1) {
		t.Fatal("TV1 was removed")
	}
	for _, d := range f.e.listWebDevices(c) {
		if d.ID == tv1 {
			t.Fatalf("lists TV1 of household B: %+v", d)
		}
	}
}

func TestNonManagerCannotLockOwnTV(t *testing.T) {
	f := newPairFixture(t)
	tv1 := f.e.tvPairedBy("TV1", f.a, f.u.ID)
	w := f.e.webDo("PUT", "/devices/"+itoa(tv1), map[string]any{"lockedProfileId": f.tom}, withCookie(f.e.confirmedCookie("ulla")))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "not_household_manager")
}

func TestManagerUnpairStillNeedsPassword(t *testing.T) {
	f := newPairFixture(t)
	tv := f.e.tvPairedBy("Mark's TV", f.a, f.m.ID)
	w := f.e.webDo("DELETE", "/devices/"+itoa(tv), nil, withCookie(f.e.webCookie("mark")))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "password_confirmation_required")
	if !f.e.deviceExists(tv) {
		t.Fatal("the TV was removed")
	}
}

func TestDevicesLockedProfileName(t *testing.T) {
	f := newPairFixture(t)
	locked, free := f.e.tvIn("Locked", f.a), f.e.tvIn("Free", f.a)
	wantStatus(t, f.e.lock(locked, f.tom), http.StatusOK)
	seen := 0
	for _, d := range f.e.listWebDevices(f.e.webCookie("mark")) {
		switch d.ID {
		case locked:
			if d.LockedProfileName == nil || *d.LockedProfileName != "Tom" {
				t.Fatalf("locked = %+v, want lockedProfileName Tom", d)
			}
			seen++
		case free:
			if d.LockedProfileName != nil {
				t.Fatalf("free = %+v, want lockedProfileName null", d)
			}
			seen++
		}
	}
	if seen != 2 {
		t.Fatal("TVs not listed")
	}
}

// A profile-only user's TV counts as theirs only while it is locked to
// their profile.
func TestProfileUserOwnTVOnlyWhileLockedToTheirProfile(t *testing.T) {
	f := newPairFixture(t)
	kept := f.e.tvPairedBy("Kept", f.a, f.p.ID)
	moved := f.e.tvPairedBy("Moved", f.a, f.p.ID)
	unlocked := f.e.tvPairedBy("Unlocked", f.a, f.p.ID)
	wantStatus(t, f.e.lock(kept, f.tom), http.StatusOK)
	wantStatus(t, f.e.lock(moved, f.sanne), http.StatusOK)
	c := f.e.webCookie("piet")
	var listed []int64
	for _, d := range f.e.listWebDevices(c) {
		if d.Kind == "tv" {
			listed = append(listed, d.ID)
		}
	}
	if len(listed) != 1 || listed[0] != kept {
		t.Fatalf("listed TVs = %v, want only %d (locked to Tom)", listed, kept)
	}
	for _, id := range []int64{moved, unlocked} {
		w := f.e.webDo("DELETE", "/devices/"+itoa(id), nil, withCookie(c))
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "device_not_found")
		if !f.e.deviceExists(id) {
			t.Fatalf("TV %d was removed", id)
		}
	}
	wantStatus(t, f.e.webDo("DELETE", "/devices/"+itoa(kept), nil, withCookie(c)), http.StatusNoContent)
	if f.e.deviceExists(kept) {
		t.Fatal("the TV locked to Tom was not removed")
	}
}

// Connect only takes https server and back URLs on the Connect name, so
// the remember pass is offered only on a secure request to that name.
func TestWebServerRememberURLOnlyOnConnectName(t *testing.T) {
	e := newEnv(t, func(cfg *Config) { cfg.ConnectURL = "https://connect.yomi.watch/" })
	get := func(opts ...reqOpt) string {
		w := e.webDo("GET", "/server", nil, opts...)
		wantStatus(t, w, http.StatusOK)
		return decodeBody[map[string]string](t, w)["rememberUrl"]
	}
	if got := get(withHost("192.168.1.10:8098")); got != "" {
		t.Errorf("plain http on the IP: rememberUrl %q, want empty", got)
	}
	if got := get(withHost("abc.s.yomi.watch:8098")); got != "" {
		t.Errorf("plain http on the Connect name: rememberUrl %q, want empty", got)
	}
	if got := get(withHost("192.168.1.10:8098"), withTLS); got != "" {
		t.Errorf("TLS on the IP: rememberUrl %q, want empty", got)
	}
	if got := get(withHost("abc.s.yomi.watch:8098"), withTLS); got != "https://connect.yomi.watch/remember" {
		t.Errorf("TLS on the Connect name: rememberUrl %q", got)
	}
}

func TestChangePasswordMustDiffer(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	var id int64
	e.db.QueryRow(`SELECT id FROM users WHERE username = 'admin'`).Scan(&id)
	temp, err := e.api.users.ResetPassword(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	c := userCookieFrom(t, e.webLogin("admin", temp, false))
	w := e.changePassword(c, temp, temp)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, apierr.CodePasswordUnchanged)
	// Still forced to change.
	w = e.webDo("GET", "/household", nil, withCookie(c))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodePasswordChangeRequired)
	wantStatus(t, e.changePassword(c, temp, "my-own-password"), http.StatusNoContent)
}

func TestUserRemovesOwnBrowserDevice(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	ds := e.listWebDevices(c)
	if len(ds) != 1 {
		t.Fatalf("devices = %+v", ds)
	}
	wantStatus(t, e.webDo("DELETE", "/devices/"+itoa(ds[0].ID), nil, withCookie(c)), http.StatusNoContent)
	if e.deviceExists(ds[0].ID) {
		t.Fatal("device still there")
	}
}

func TestAdminBrowserCannotBeRemovedInList(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.newUser("mgr", 1, 0, true)
	ck := e.webCookie("mgr")
	seen := false
	for _, d := range e.listWebDevices(ck) {
		if d.Username != nil && *d.Username == "admin" {
			seen = true
			if d.CanRemove {
				t.Fatalf("admin browser removable: %+v", d)
			}
		}
	}
	if !seen {
		t.Fatal("admin browser not listed")
	}
}

func TestServerAdminWithoutManageRightUsesHousehold(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	if _, err := e.db.Exec(`UPDATE users SET can_manage = 0 WHERE username = 'admin'`); err != nil {
		t.Fatal(err)
	}
	w := e.webLogin("admin", "secret-password", false)
	wantStatus(t, w, http.StatusOK)
	c := userCookieFrom(t, w)
	wantStatus(t, e.webDo("GET", "/household", nil, withCookie(c)), http.StatusOK)
}

func TestHouseholdListsIsAdmin(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.newUser("mgr", 1, 0, true)
	c := e.webCookie("mgr")
	w := e.webDo("GET", "/household", nil, withCookie(c))
	wantStatus(t, w, http.StatusOK)
	h := decodeBody[struct {
		Users []struct {
			Username string `json:"username"`
			IsAdmin  bool   `json:"isAdmin"`
		} `json:"users"`
	}](t, w)
	got := map[string]bool{}
	for _, u := range h.Users {
		got[u.Username] = u.IsAdmin
	}
	if !got["admin"] || got["mgr"] {
		t.Fatalf("isAdmin = %v", got)
	}
}

// A server admin without the household right manages the household's
// devices like a manager: every TV is listed, can be locked and removed.
func TestServerAdminWithoutManageRightManagesDevices(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	boss := e.newUser("boss", 1, 0, false)
	if _, err := e.db.Exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	tv := e.deviceID(e.pairIn("Living room", 1))
	c := e.confirmedCookie("boss")
	w := e.webDo("GET", "/devices", nil, withUserCookie(c))
	wantStatus(t, w, http.StatusOK)
	list := decodeBody[struct {
		Devices []struct {
			ID      int64 `json:"id"`
			CanLock bool  `json:"canLock"`
		} `json:"devices"`
	}](t, w)
	found := false
	for _, d := range list.Devices {
		if d.ID == tv {
			found = true
			if !d.CanLock {
				t.Fatal("TV listed without canLock")
			}
		}
	}
	if !found {
		t.Fatalf("household TV not listed: %+v", list.Devices)
	}
	wantStatus(t, e.webDo("DELETE", "/devices/"+strconv.FormatInt(tv, 10), nil, withUserCookie(c)), http.StatusNoContent)
	if e.deviceExists(tv) {
		t.Fatal("TV not removed")
	}
}
