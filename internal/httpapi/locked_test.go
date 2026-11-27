package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// lock locks a device to a profile through the admin API (0 unlocks).
func (e *env) lock(device, profile int64) *httptest.ResponseRecorder {
	e.t.Helper()
	var v any = profile
	if profile == 0 {
		v = nil
	}
	return e.adminDo("PUT", "/devices/"+itoa(device), map[string]any{"lockedProfileId": v})
}

func (e *env) addUser(name string, household int64, profile any) int64 {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO users(username, password_hash, household_id, profile_id, created_at)
		VALUES(?, 'x', ?, ?, 0)`, name, household, profile)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func TestLockedDeviceListsOnlyItsProfile(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a, b := e.profile("A"), e.profile("B")
	if got := serverProfileIDs(t, e, tok); len(got) != 2 {
		t.Fatalf("before lock: %v", got)
	}
	w := e.lock(e.deviceID(tok), a)
	wantStatus(t, w, 200)
	if got := decodeBody[map[string]any](t, w)["lockedProfileId"]; got != float64(a) {
		t.Fatalf("lockedProfileId = %v, want %d", got, a)
	}
	if got := serverProfileIDs(t, e, tok); len(got) != 1 || got[0] != a {
		t.Fatalf("locked: %v, want [%d]", got, a)
	}
	wantStatus(t, e.lock(e.deviceID(tok), 0), 200)
	if got := serverProfileIDs(t, e, tok); len(got) != 2 {
		t.Fatalf("after unlock: %v (b=%d)", got, b)
	}
}

func TestLockedDeviceCannotSelectOther(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a, b := e.profile("A"), e.profile("B")
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(b)+"/select", map[string]string{}, withBearer(tok))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "profile_locked")
	e.selectProfile(tok, a)
}

func TestLockingRevokesOtherSessions(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a, b := e.profile("A"), e.profile("B")
	sessB := e.selectProfile(tok, b)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sessB)), 200)
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	w := e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sessB))
	wantStatus(t, w, http.StatusUnauthorized)
}

func TestLockedProfileStillAsksPIN(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a := e.profile("A")
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(a)+"/pin", map[string]string{"pin": "1234"}), 204)
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(a)+"/select", map[string]string{}, withBearer(tok))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "wrong_pin")
}

func TestMoveLockedDeviceRefused(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	tok := e.pairIn("TV", 1)
	id := e.deviceID(tok)
	wantStatus(t, e.lock(id, e.profile("A")), 200)
	w := e.adminDo("PUT", "/devices/"+itoa(id), map[string]any{"householdId": h2})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "device_locked_to_profile")
	if e.deviceHousehold(id) == h2 {
		t.Fatal("locked device moved")
	}
}

func TestLockToProfileOfOtherHouseholdRefused(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	tok := e.pairIn("TV", 1)
	id := e.deviceID(tok)
	foreign := e.profileIn("F", h2)
	w := e.lock(id, foreign)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
	if got := serverProfileIDs(t, e, tok); len(got) != 0 {
		t.Fatalf("profiles = %v; the failed lock must leave the device unlocked", got)
	}
}

func TestDeleteProfileRemovesLockedDevicesAndUsers(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("Kitchen")
	e.pair("Living room")
	a := e.profile("A")
	id := e.deviceID(tok)
	wantStatus(t, e.lock(id, a), 200)
	watcher := e.addUser("anna", 1, a)
	e.addUser("free", 1, nil)

	w := e.adminDo("GET", "/profiles/"+itoa(a)+"/dependents", nil)
	wantStatus(t, w, 200)
	dep := decodeBody[struct {
		Users []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"users"`
		Devices []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"devices"`
	}](t, w)
	if len(dep.Users) != 1 || dep.Users[0].ID != watcher || dep.Users[0].Username != "anna" ||
		len(dep.Devices) != 1 || dep.Devices[0].ID != id || dep.Devices[0].Name != "Kitchen" {
		t.Fatalf("dependents = %+v", dep)
	}
	wantError(t, e.adminDo("GET", "/profiles/9999/dependents", nil), "profile_not_found")

	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(a), nil), http.StatusNoContent)
	for _, d := range e.devices() {
		if d.ID == id {
			t.Fatal("locked device survived its profile")
		}
	}
	if got := len(e.devices()); got != 1 {
		t.Fatalf("devices = %d, want 1", got)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM users WHERE username != 'admin'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("users = %d, %v; want only the free user", n, err)
	}
	if got := e.eventsOf("device_removed"); len(got) != 1 || got[0].Data["name"] != "Kitchen" {
		t.Fatalf("device_removed events = %+v", got)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok)), http.StatusUnauthorized)
}

func TestDeleteEmptyHouseholdWithUsers(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	e.addUser("free", h2, nil)
	if _, err := e.db.Exec(`INSERT INTO invitations(token_hash, household_id, created_at, expires_at)
		VALUES('h', ?, 0, 1)`, h2); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.adminDo("DELETE", "/households/"+itoa(h2), nil), http.StatusNoContent)
	var n int
	if err := e.db.QueryRow(`SELECT (SELECT COUNT(*) FROM users WHERE username != 'admin') + (SELECT COUNT(*) FROM invitations)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("leftover users/invitations = %d, %v", n, err)
	}
}

func TestMoveProfileWithLockedDeviceRefused(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	tok := e.pairIn("TV", 1)
	a := e.profile("A")
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	w := e.adminDo("PUT", "/profiles/"+itoa(a), map[string]any{"name": "Renamed", "householdId": h2})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "profile_has_dependents")
	var hh int64
	var name string
	if err := e.db.QueryRow(`SELECT household_id, name FROM profiles WHERE id = ?`, a).Scan(&hh, &name); err != nil || hh != 1 || name != "A" {
		t.Fatalf("profile = %d %q, %v; want unchanged", hh, name, err)
	}
	// Same household is no move; unlocking makes a move possible.
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(a), map[string]any{"householdId": 1}), 204)
	wantStatus(t, e.lock(e.deviceID(tok), 0), 200)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(a), map[string]any{"householdId": h2}), 204)
}

func TestMoveProfileWithProfileUserRefused(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	a := e.profile("A")
	e.addUser("anna", 1, a)
	w := e.adminDo("PUT", "/profiles/"+itoa(a), map[string]any{"householdId": h2})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "profile_has_dependents")
}

func TestUpdateDeviceIsAtomic(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Other")
	tok := e.pairIn("TV", 1)
	id := e.deviceID(tok)
	e.profile("A")
	foreign := e.profileIn("F", 1) // in household 1, not in h2
	w := e.adminDo("PUT", "/devices/"+itoa(id), map[string]any{"name": "New", "householdId": h2, "lockedProfileId": foreign})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
	for _, d := range e.devices() {
		if d.ID == id && (d.HouseholdID != 1 || d.Name != "TV") {
			t.Fatalf("device = %+v, want unchanged", d)
		}
	}
	// A locked device renamed and "moved" to its own household: no 409.
	wantStatus(t, e.lock(id, foreign), 200)
	wantStatus(t, e.adminDo("PUT", "/devices/"+itoa(id), map[string]any{"name": "Same", "householdId": 1}), 200)
	// A refused move does not rename.
	w = e.adminDo("PUT", "/devices/"+itoa(id), map[string]any{"name": "Nope", "householdId": h2})
	wantStatus(t, w, http.StatusConflict)
	for _, d := range e.devices() {
		if d.ID == id && d.Name != "Same" {
			t.Fatalf("name = %q, want Same", d.Name)
		}
	}
	// Unlock and move together works.
	wantStatus(t, e.adminDo("PUT", "/devices/"+itoa(id), map[string]any{"householdId": h2, "lockedProfileId": nil}), 200)
	if e.deviceHousehold(id) != h2 {
		t.Fatal("device not moved")
	}
}

func TestLockingStopsPlaysOfOtherProfiles(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a, b := e.profile("A"), e.profile("B")
	item, _ := e.movie("Alpha", probeH264, "")
	// A play of the locked profile goes on ...
	pa := e.play(e.selectProfile(tok, a), item, 0)
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	if len(e.player.stopped) != 0 {
		t.Fatalf("stopped = %v, want none (%s is the locked profile's)", e.player.stopped, pa.SessionID)
	}
	// ... one of another profile stops when the lock is set.
	wantStatus(t, e.lock(e.deviceID(tok), 0), 200)
	pb := e.play(e.selectProfile(tok, b), item, 0)
	e.player.stopped = nil
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != pb.SessionID {
		t.Fatalf("stopped = %v, want [%s]", e.player.stopped, pb.SessionID)
	}
}

func TestDeleteProfileStopsLockedDevicePlays(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	a := e.profile("A")
	sess := e.selectProfile(tok, a)
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sess, item, 0)
	wantStatus(t, e.lock(e.deviceID(tok), a), 200)
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(a), nil), http.StatusNoContent)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != p.SessionID {
		t.Fatalf("stopped = %v, want [%s]", e.player.stopped, p.SessionID)
	}
}
