package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

type householdResp struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ProfileCount int    `json:"profileCount"`
	DeviceCount  int    `json:"deviceCount"`
}

type adminProfileResp struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	HasPin      bool   `json:"hasPin"`
	HouseholdID int64  `json:"householdId"`
	MaxAge      *int   `json:"maxAge"`
}

type adminDeviceResp struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	HouseholdID int64  `json:"householdId"`
}

// household creates a household through the admin API.
func (e *env) household(name string) int64 {
	e.t.Helper()
	w := e.adminDo("POST", "/households", map[string]string{"name": name})
	wantStatus(e.t, w, http.StatusCreated)
	return decodeBody[householdResp](e.t, w).ID
}

// pairIn pairs a TV into the given household and returns the device token.
func (e *env) pairIn(name string, household int64) string {
	e.t.Helper()
	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": name}, withRemote("10.9.9.9:1"))
	wantStatus(e.t, w, 200)
	code := decodeBody[map[string]string](e.t, w)["code"]
	wantStatus(e.t, e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": household}), 200)
	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": code, "deviceName": name}, withRemote("10.9.9.9:1"))
	wantStatus(e.t, w, 200)
	return decodeBody[map[string]string](e.t, w)["deviceToken"]
}

// profileIn creates a profile in household through the admin API.
func (e *env) profileIn(name string, household int64) int64 {
	e.t.Helper()
	w := e.adminDo("POST", "/profiles", map[string]any{"name": name, "householdId": household})
	wantStatus(e.t, w, http.StatusCreated)
	return decodeBody[adminProfileResp](e.t, w).ID
}

func (e *env) devices() []adminDeviceResp {
	e.t.Helper()
	w := e.adminDo("GET", "/devices", nil)
	wantStatus(e.t, w, 200)
	return decodeBody[[]adminDeviceResp](e.t, w)
}

func (e *env) deviceID(tok string) int64 {
	e.t.Helper()
	id, err := e.auth.AuthenticateToken(e.t.Context(), tok)
	if err != nil {
		e.t.Fatal(err)
	}
	return id.DeviceID
}

func (e *env) deviceHousehold(id int64) int64 {
	e.t.Helper()
	for _, d := range e.devices() {
		if d.ID == id {
			return d.HouseholdID
		}
	}
	e.t.Fatalf("device %d not listed", id)
	return 0
}

func serverProfileIDs(t *testing.T, e *env, devTok string) []int64 {
	t.Helper()
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok))
	wantStatus(t, w, 200)
	body := decodeBody[struct {
		Profiles []map[string]any `json:"profiles"`
	}](t, w)
	ids := []int64{}
	for _, p := range body.Profiles {
		// The TV shape is {id, name, color, hasPin, maxAge, hideSpoilers}.
		if len(p) != 6 || p["hideSpoilers"] == nil || p["name"] == nil || p["color"] == nil || p["hasPin"] == nil {
			t.Fatalf("profile shape = %v", p)
		}
		ids = append(ids, int64(p["id"].(float64)))
	}
	return ids
}

func TestServerListsOwnHouseholdOnly(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Grandparents")
	anna := e.profileIn("Anna", 1)
	grandpa := e.profileIn("Grandpa", h2)
	devA := e.pairIn("Living room", 1)
	devB := e.pairIn("Grandparents TV", h2)
	if got := serverProfileIDs(t, e, devA); len(got) != 1 || got[0] != anna {
		t.Fatalf("household 1 TV sees %v, want [%d]", got, anna)
	}
	if got := serverProfileIDs(t, e, devB); len(got) != 1 || got[0] != grandpa {
		t.Fatalf("household 2 TV sees %v, want [%d]", got, grandpa)
	}
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(grandpa)+"/select", map[string]string{}, withBearer(devA))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
}

func TestClaimStoresHousehold(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Grandparents")
	local := e.pairIn("Bedroom", h2)
	if got := e.deviceHousehold(e.deviceID(local)); got != h2 {
		t.Fatalf("local: device household = %d, want %d", got, h2)
	}

	e.connect.claimErr = nil
	w := e.adminDo("POST", "/devices/claim", map[string]any{"code": "K7P4QX", "householdId": h2})
	wantStatus(t, w, 200)
	if decodeBody[map[string]string](t, w)["source"] != "connect" {
		t.Fatalf("claim = %s", w.Body)
	}
	if len(e.connect.targets) != 1 || e.connect.targets[0].HouseholdID != h2 {
		t.Fatalf("Connect.Claim targets = %v, want household %d", e.connect.targets, h2)
	}
	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": "K7P4QX"}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, 200)
	tok := decodeBody[map[string]string](t, w)["deviceToken"]
	if got := e.deviceHousehold(e.deviceID(tok)); got != h2 {
		t.Fatalf("connect: device household = %d, want %d", got, h2)
	}
}

func TestClaimDefaultsToOnlyHousehold(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("Living room") // no householdId
	if got := e.deviceHousehold(e.deviceID(tok)); got != 1 {
		t.Fatalf("device household = %d, want 1", got)
	}
	// The only household need not be household 1.
	h2 := e.household("Flat")
	wantStatus(t, e.adminDo("DELETE", "/devices/"+itoa(e.deviceID(tok)), nil), http.StatusNoContent)
	// The administrator of the setup moves out first (household 1 would
	// take the account with it), and signs in again there.
	if _, err := e.db.Exec(`UPDATE users SET household_id = ? WHERE username = 'admin'`, h2); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.adminDo("DELETE", "/households/1", nil), http.StatusNoContent)
	e.adminCookie = e.loginCookie("admin", "secret-password", true)
	tok = e.pair("Kitchen")
	if got := e.deviceHousehold(e.deviceID(tok)); got != h2 {
		t.Fatalf("device household = %d, want %d", got, h2)
	}
	w := e.adminDo("POST", "/profiles", map[string]any{"name": "Anna"})
	wantStatus(t, w, http.StatusCreated)
	if p := decodeBody[adminProfileResp](t, w); p.HouseholdID != h2 {
		t.Fatalf("profile household = %d, want %d", p.HouseholdID, h2)
	}
}

func TestClaimRequiresHouseholdWhenSeveral(t *testing.T) {
	e := newEnv(t)
	e.household("Grandparents")
	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "TV"}, withRemote("10.9.9.9:1"))
	code := decodeBody[map[string]string](t, w)["code"]
	w = e.adminDo("POST", "/devices/claim", map[string]any{"code": code})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "household_required")
	w = e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": 999})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Anna"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "household_required")
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Anna", "householdId": 999})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")
	if n := len(e.connect.claimed); n != 0 {
		t.Fatalf("Connect.Claim called %d times", n)
	}
}

func TestDeleteHouseholdOnlyWhenEmpty(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Grandparents")
	p := e.profileIn("Grandpa", h2)
	w := e.adminDo("DELETE", "/households/"+itoa(h2), nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "household_not_empty")
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p), nil), http.StatusNoContent)

	tok := e.pairIn("Grandparents TV", h2)
	w = e.adminDo("DELETE", "/households/"+itoa(h2), nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "household_not_empty")
	wantStatus(t, e.adminDo("DELETE", "/devices/"+itoa(e.deviceID(tok)), nil), http.StatusNoContent)

	// A pending pairing code for the household does not block deleting it;
	// the code is dropped, so no TV can land in a removed household.
	w = e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "TV"}, withRemote("10.9.9.9:1"))
	code := decodeBody[map[string]string](t, w)["code"]
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]any{"code": code, "householdId": h2}), 200)

	wantStatus(t, e.adminDo("DELETE", "/households/"+itoa(h2), nil), http.StatusNoContent)
	w = e.adminDo("DELETE", "/households/"+itoa(h2), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")
	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": code}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, http.StatusBadRequest)

	// The last household cannot be deleted.
	w = e.adminDo("DELETE", "/households/1", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "last_household")
}

func TestHouseholdsCRUD(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/households", map[string]string{"name": "  Grandparents  "})
	wantStatus(t, w, http.StatusCreated)
	h := decodeBody[householdResp](t, w)
	if h.Name != "Grandparents" || h.ID == 0 {
		t.Fatalf("created = %+v", h)
	}
	for _, body := range []any{map[string]string{"name": "  "}, map[string]string{}, map[string]string{"name": strings.Repeat("x", 41)}} {
		w = e.adminDo("POST", "/households", body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_household_name")
	}
	wantStatus(t, e.adminDo("POST", "/households", map[string]string{"name": strings.Repeat("é", 40)}), http.StatusCreated)

	e.profileIn("Grandpa", h.ID)
	e.pairIn("TV", h.ID)
	w = e.adminDo("PUT", "/households/"+itoa(h.ID), map[string]string{"name": "Grandpa & Grandma"})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[householdResp](t, w); got.Name != "Grandpa & Grandma" || got.ProfileCount != 1 || got.DeviceCount != 1 {
		t.Fatalf("updated = %+v", got)
	}
	w = e.adminDo("PUT", "/households/"+itoa(h.ID), map[string]string{"name": ""})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_household_name")
	w = e.adminDo("PUT", "/households/999", map[string]string{"name": "X"})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")

	w = e.adminDo("GET", "/households", nil)
	wantStatus(t, w, 200)
	list := decodeBody[[]householdResp](t, w)
	if len(list) != 3 || list[0].ID != 1 || list[0].Name != "Home" || list[1].Name != "Grandpa & Grandma" || list[1].ProfileCount != 1 || list[1].DeviceCount != 1 {
		t.Fatalf("households = %+v", list)
	}
}

func TestProfileColourKeys(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": "Anna", "color": "coral"})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[adminProfileResp](t, w)
	if p.Color != "coral" || p.HouseholdID != 1 || p.MaxAge != nil {
		t.Fatalf("created = %+v", p)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bob"})
	wantStatus(t, w, http.StatusCreated)
	if c := decodeBody[adminProfileResp](t, w).Color; c != "amber" {
		t.Fatalf("default colour = %q, want amber", c)
	}
	for _, c := range []string{"#123456", "", "Coral", "red"} {
		w = e.adminDo("POST", "/profiles", map[string]any{"name": "X", "color": c})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_color")
		w = e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"color": c})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_color")
	}
	for _, c := range []string{"amber", "green", "blue", "purple", "pink", "coral", "lime", "sand"} {
		wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"color": c}), http.StatusNoContent)
	}
	w = e.adminDo("GET", "/profiles", nil)
	list := decodeBody[[]adminProfileResp](t, w)
	if len(list) != 2 || list[0].Color != "sand" || list[0].HouseholdID != 1 {
		t.Fatalf("profiles = %s", w.Body)
	}
	// The TV sees the colour key.
	tok := e.pair("TV")
	if w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok)); !strings.Contains(w.Body.String(), `"color":"sand"`) {
		t.Fatalf("server = %s", w.Body)
	}
}

func TestMoveDeviceHouseholdRevokesForeignSessions(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Grandparents")
	anna := e.profileIn("Anna", 1)
	grandpa := e.profileIn("Grandpa", h2)
	devTok := e.pairIn("Living room", 1)
	dev := e.deviceID(devTok)
	sesTok := e.selectProfile(devTok, anna)
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)

	w := e.adminDo("PUT", "/devices/"+itoa(dev), map[string]any{"householdId": h2})
	wantStatus(t, w, http.StatusOK)
	if d := decodeBody[adminDeviceResp](t, w); d.HouseholdID != h2 || d.Name != "Living room" {
		t.Fatalf("device = %+v", d)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusUnauthorized)
	if len(e.player.stopped) != 1 {
		t.Fatalf("playback of the old household's profile still running (stopped %v)", e.player.stopped)
	}
	if got := serverProfileIDs(t, e, devTok); len(got) != 1 || got[0] != grandpa {
		t.Fatalf("moved TV sees %v, want [%d]", got, grandpa)
	}
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(anna)+"/select", map[string]string{}, withBearer(devTok))
	wantStatus(t, w, http.StatusNotFound)
	grandpaTok := e.selectProfile(devTok, grandpa)

	// Renaming only keeps the session of the household's profile.
	w = e.adminDo("PUT", "/devices/"+itoa(dev), map[string]any{"name": "  Den  ", "householdId": h2})
	wantStatus(t, w, http.StatusOK)
	if d := decodeBody[adminDeviceResp](t, w); d.Name != "Den" {
		t.Fatalf("device = %+v", d)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(grandpaTok)), http.StatusOK)

	for _, c := range []struct {
		path   string
		body   map[string]any
		status int
		code   string
	}{
		{"/devices/" + itoa(dev), map[string]any{"name": " "}, 400, "invalid_device_name"},
		{"/devices/" + itoa(dev), map[string]any{"name": strings.Repeat("x", 61)}, 400, "invalid_device_name"},
		{"/devices/" + itoa(dev), map[string]any{"householdId": 999}, 404, "household_not_found"},
		{"/devices/999", map[string]any{"name": "X"}, 404, "device_not_found"},
	} {
		w = e.adminDo("PUT", c.path, c.body)
		wantStatus(t, w, c.status)
		wantError(t, w, c.code)
	}
	wantStatus(t, e.adminDo("PUT", "/devices/"+itoa(dev), map[string]any{"name": strings.Repeat("x", 60)}), http.StatusOK)
}

func TestMoveProfileHouseholdRevokesForeignSessions(t *testing.T) {
	e := newEnv(t)
	h2 := e.household("Grandparents")
	anna := e.profileIn("Anna", 1)
	devA := e.pairIn("Living room", 1)
	devB := e.pairIn("Grandparents TV", h2)
	sesTok := e.selectProfile(devA, anna)

	w := e.adminDo("PUT", "/profiles/"+itoa(anna), map[string]any{"householdId": 999})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "household_not_found")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusOK)

	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(anna), map[string]any{"householdId": h2}), http.StatusNoContent)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusUnauthorized)
	if got := serverProfileIDs(t, e, devA); len(got) != 0 {
		t.Fatalf("old household's TV sees %v", got)
	}
	if got := serverProfileIDs(t, e, devB); len(got) != 1 || got[0] != anna {
		t.Fatalf("new household's TV sees %v", got)
	}
	e.selectProfile(devB, anna)
}
