package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

func TestSetupWorksOnlyOnce(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil)
	if decodeBody[map[string]any](t, w)["setUp"] != false {
		t.Fatal("must not be set up yet")
	}
	w = e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("short"))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "password_too_short")

	w = e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"))
	wantStatus(t, w, http.StatusCreated)
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 30*24*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/status", nil, withCookie(c)), 200)

	w = e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("yet-another-password"))
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "already_set_up")
	// The original password stays valid.
	w = e.login("admin", "yet-another-password", false)
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "invalid_credentials")
	wantStatus(t, e.login("admin", "secret-password", false), http.StatusOK)
}

func TestTVTokensGiveNoAdminAccess(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	adminProfile := e.profile("Admin")
	sesTok := e.selectProfile(devTok, adminProfile)

	for _, tok := range []string{devTok, sesTok} {
		for _, path := range []string{"/status", "/devices", "/profiles", "/settings"} {
			w := e.do(e.h, "GET", "/admin/api/v1"+path, nil, withBearer(tok))
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s with %s…: status %d, want 401", path, tok[:3], w.Code)
			}
		}
		// Pasted as a cookie too: no valid user session.
		w := e.do(e.h, "GET", "/admin/api/v1/status", nil, withCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: tok}))
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, "admin_unauthorized")
		w = e.do(e.h, "POST", "/admin/api/v1/devices/claim", map[string]string{"code": "ABCDEF"}, withBearer(tok))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	// No CORS on the admin API.
	w := e.do(e.h, "GET", "/admin/api/v1/status", nil)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("the admin API must not send CORS headers")
	}
}

func TestAdminChangesRequireJSON(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	w := e.do(e.h, "POST", "/admin/api/v1/profiles", nil, withCookie(e.adminCookie),
		withHeader("Content-Type", "application/x-www-form-urlencoded"))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
	wantError(t, w, "json_required")
	w = e.do(e.h, "DELETE", "/admin/api/v1/devices/1", nil, withCookie(e.adminCookie))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
}

// Signing out on the web ends the admin API's access too: it is one session.
func TestLogoutEndsAdminAccess(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	c := e.loginCookie("admin", "secret-password", false)
	wantStatus(t, e.as(c, "GET", "/status", nil), http.StatusOK)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/web/logout", map[string]string{}, withCookie(c)), http.StatusNoContent)
	w := e.as(c, "GET", "/status", nil)
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "admin_unauthorized")
	// The setup's own session is another one and still works.
	wantStatus(t, e.adminDo("GET", "/status", nil), http.StatusOK)
}

func TestLibraryPathValidation(t *testing.T) {
	e := newEnv(t)
	for _, d := range []string{"movies", "movies/action", "series", "music"} {
		os.MkdirAll(filepath.Join(e.media, d), 0o755)
	}
	outside := t.TempDir()
	cases := []struct {
		path string
		code int
		err  string
	}{
		{outside, http.StatusBadRequest, "path_outside_media"},
		{filepath.Join(e.media, "movies", "..", ".."), http.StatusBadRequest, "path_outside_media"},  // via ..
		{filepath.Join(e.media, "movies", "action"), http.StatusBadRequest, "path_overlaps_library"}, // inside an existing library
		{e.media, http.StatusBadRequest, "path_overlaps_library"},                                    // around an existing library
		{filepath.Join(e.media, "does-not-exist"), http.StatusBadRequest, "path_not_folder"},
		{"relative/path", http.StatusBadRequest, "path_not_absolute"},
		{filepath.Join(e.media, "series"), http.StatusCreated, ""},
	}
	for _, c := range cases {
		w := e.adminDo("POST", "/libraries", map[string]string{"kind": "series", "path": c.path})
		if w.Code != c.code {
			t.Errorf("%s: status %d, want %d (%s)", c.path, w.Code, c.code, w.Body)
		} else if c.code != http.StatusCreated {
			wantError(t, w, c.err)
		}
	}
	w := e.adminDo("POST", "/libraries", map[string]string{"kind": "films", "path": filepath.Join(e.media, "music")})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_library_kind")
	// A symlink inside MediaDir pointing outside counts as outside.
	link := filepath.Join(e.media, "link")
	if err := os.Symlink(outside, link); err == nil {
		wantStatus(t, e.adminDo("POST", "/libraries", map[string]string{"kind": "movies", "path": link}), http.StatusBadRequest)
	}
	// Updating to a nested folder is not allowed either.
	w = e.adminDo("PUT", "/libraries/"+itoa(e.lib), map[string]string{"path": filepath.Join(e.media, "series")})
	wantStatus(t, w, http.StatusBadRequest)
	w = e.adminDo("PUT", "/libraries/"+itoa(e.lib), map[string]string{"path": filepath.Join(e.media, "music")})
	wantStatus(t, w, 200)
	w = e.adminDo("GET", "/libraries", nil)
	if !strings.Contains(w.Body.String(), "music") || !strings.Contains(w.Body.String(), `"kind":"movies"`) {
		t.Fatalf("libraries = %s", w.Body)
	}
}

func TestScanRunsInBackgroundThenEnriches(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusAccepted)
	if s := decodeBody[map[string]string](t, w)["status"]; s != "started" {
		t.Fatalf("status = %q", s)
	}
	e.api.Wait()
	if len(e.scanner.scanned) != 1 || e.scanner.scanned[0] != e.lib || e.matcher.enriched != 1 || e.matcher.backfilled != 1 {
		t.Fatalf("scanned %v, enriched %d, backfilled %d", e.scanner.scanned, e.matcher.enriched, e.matcher.backfilled)
	}
	if e.matcher.backfillLimit != tmdb.BackfillLimit {
		t.Fatalf("backfill limit %d, want %d", e.matcher.backfillLimit, tmdb.BackfillLimit)
	}
	w = e.adminDo("POST", "/libraries/999/scan", map[string]string{})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "library_not_found")
}

func TestUnmatchedAndAssign(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Unknown", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, item)
	w := e.adminDo("GET", "/unmatched", nil)
	if !strings.Contains(w.Body.String(), `"title":"Unknown"`) || !strings.Contains(w.Body.String(), `"path":"/media/movies/Unknown.mkv"`) ||
		!strings.Contains(w.Body.String(), `"kind":"movie"`) {
		t.Fatalf("unrecognized = %s", w.Body)
	}
	wantStatus(t, e.adminDo("POST", "/items/"+itoa(item)+"/assign", map[string]int{"tmdbId": 603}), http.StatusNoContent)
	if len(e.matcher.assigned) != 1 || e.matcher.assigned[0] != [2]int64{item, 603} {
		t.Fatalf("assign = %v", e.matcher.assigned)
	}
	e.matcher.err = &tmdb.APIError{Path: "/movie/1", Status: 404}
	w = e.adminDo("POST", "/items/"+itoa(item)+"/assign", map[string]int{"tmdbId": 1})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "tmdb_id_not_found")
}

func TestClaimFallsBackToConnect(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{connect.ErrCodeUnknown, http.StatusNotFound, "pairing_code_unknown"},
		{connect.ErrCodeExpired, http.StatusNotFound, "pairing_code_expired"},
		{connect.ErrCodeUsed, http.StatusConflict, "pairing_code_used"},
		{connect.ErrTooMany, http.StatusTooManyRequests, "rate_limited"},
		{connect.ErrUnavailable, http.StatusBadGateway, "connect_unreachable"},
		{connect.ErrNotRegistered, http.StatusServiceUnavailable, "connect_not_registered"},
		{connect.ErrNoAddress, http.StatusServiceUnavailable, "connect_no_address"},
	}
	for _, c := range cases {
		e.connect.claimErr = c.err
		w := e.adminDo("POST", "/devices/claim", map[string]string{"code": "XYZ234"})
		wantStatus(t, w, c.status)
		wantError(t, w, c.code)
	}
	if len(e.connect.claimed) != len(cases) {
		t.Fatalf("Connect.Claim called %d times", len(e.connect.claimed))
	}
}

func TestDevicesListAndRemove(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	w := e.adminDo("GET", "/devices", nil)
	devs := decodeBody[[]struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}](t, w)
	if len(devs) != 1 || devs[0].Name != "Living room" {
		t.Fatalf("devices = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", "/devices/"+itoa(devs[0].ID), nil), http.StatusNoContent)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusUnauthorized)
	if len(e.player.stopped) != 1 {
		t.Fatal("playback session of a removed device still running")
	}
}

func TestProfilesCRUD(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": " Anna ", "color": "amber"})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[profileJSON](t, w)
	if p.Name != "Anna" {
		t.Fatalf("first profile = %+v", p)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bob"})
	wantStatus(t, w, http.StatusCreated)
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"name": ""}, "invalid_profile_name"},
		{map[string]any{"color": "green"}, "profile_name_required"},
		{map[string]any{"name": "X", "color": "red"}, "invalid_color"},
		{map[string]any{"name": "X", "pin": "12"}, "invalid_pin"},
	} {
		w = e.adminDo("POST", "/profiles", c.body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"name": "Anna B"}), http.StatusNoContent)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID)+"/pin", map[string]any{"pin": "12a4"}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p.ID)+"/pin", nil), http.StatusNoContent)
	w = e.adminDo("GET", "/profiles", nil)
	if !strings.Contains(w.Body.String(), `"name":"Anna B"`) {
		t.Fatalf("profiles = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p.ID), nil), http.StatusNoContent)
	w = e.adminDo("DELETE", "/profiles/"+itoa(p.ID), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
}

func TestSettingsAndTMDBKey(t *testing.T) {
	e := newEnv(t)
	if k := e.api.TMDBKey(); k != "builtin" {
		t.Fatalf("without keys = %q", k)
	}
	e.connect.key = "from-connect"
	if k := e.api.TMDBKey(); k != "from-connect" {
		t.Fatalf("connect = %q", k)
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"serverName": "Home", "language": "en-US", "tmdbKey": "own-key"})
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "own-key") {
		t.Fatal("the TMDB key must not come back")
	}
	if k := e.api.TMDBKey(); k != "own-key" {
		t.Fatalf("own = %q", k)
	}
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.ServerName != "Home" || s.TMDBKeySource != "own" {
		t.Fatalf("settings = %+v", s)
	}
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"customUrl": "http://insecure.example.com"}, "invalid_custom_url"},
		{map[string]any{"serverName": " "}, "invalid_server_name"},
		{map[string]any{"tmdbKey": "a b"}, "invalid_tmdb_key"},
	} {
		w = e.adminDo("PUT", "/settings", c.body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "https://media.example.com"}), 200)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"tmdbKey": ""}), 200)
	if k := e.api.TMDBKey(); k != "from-connect" {
		t.Fatalf("after clearing = %q", k)
	}
	// The stored custom URL only takes effect after a restart: the
	// effective one stays the one from startup (none here).
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.CustomURL != "https://media.example.com" || s.CustomURLEffective != "" || s.CustomURLSource != "" {
		t.Fatalf("custom URL = %+v", s)
	}
	// The server name appears on the TV.
	devTok := e.pair("Tv")
	w = e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok))
	if !strings.Contains(w.Body.String(), `"name":"Home"`) {
		t.Fatalf("server = %s", w.Body)
	}
}

func TestHardwareRetestAndStatus(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/hardware/test", map[string]string{})
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"kind":"vaapi"`) {
		t.Fatalf("hardware = %s", w.Body)
	}
	var saved string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'hardware'`).Scan(&saved)
	if !strings.Contains(saved, "vaapi") {
		t.Fatalf("not stored: %q", saved)
	}
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	w = e.adminDo("GET", "/status", nil)
	wantStatus(t, w, 200)
	body := w.Body.String()
	for _, want := range []string{`"kind":"vaapi"`, `"title":"Alpha"`, `"profileName":"Anna"`, `"registered":true`} {
		if !strings.Contains(body, want) {
			t.Errorf("status lacks %s: %s", want, body)
		}
	}
}

// GET /settings reports the custom URL in use since startup and where it
// came from, next to the stored setting.
func TestSettingsEffectiveCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.CustomURL, c.CustomURLSource = "https://env.example.org", "env"
	})
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.CustomURL != "" || s.CustomURLEffective != "https://env.example.org" || s.CustomURLSource != "env" {
		t.Fatalf("env: %+v", s)
	}
	w := e.adminDo("GET", "/settings", nil)
	for _, k := range []string{`"customUrlEffective":`, `"customUrlSource":`} {
		if !strings.Contains(w.Body.String(), k) {
			t.Fatalf("missing %s in %s", k, w.Body)
		}
	}

	e = newEnv(t, func(c *Config) {
		c.CustomURL, c.CustomURLSource = "https://tv.example.com", "setting"
	})
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "https://tv.example.com"}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.CustomURL != "https://tv.example.com" || s.CustomURLEffective != "https://tv.example.com" || s.CustomURLSource != "setting" {
		t.Fatalf("setting: %+v", s)
	}
}

// A stored custom URL that was rejected at startup is reported as such, so
// the UI does not promise it takes effect after a restart. Once a different
// value is saved, the flag no longer applies.
func TestSettingsCustomURLRejected(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURLRejected = "http://insecure.example.com" })
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'http://insecure.example.com')`); err != nil {
		t.Fatal(err)
	}
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if !s.CustomURLRejected || s.CustomURL != "http://insecure.example.com" || s.CustomURLEffective != "" {
		t.Fatalf("rejected: %+v", s)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "https://tv.example.com"}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.CustomURLRejected {
		t.Fatalf("after saving a new address: %+v", s)
	}
	// Always present in the JSON.
	e = newEnv(t)
	w := e.adminDo("GET", "/settings", nil)
	if !strings.Contains(w.Body.String(), `"customUrlRejected":false`) {
		t.Fatalf("missing customUrlRejected in %s", w.Body)
	}
}

// A movie or series with a tmdb_id is matched, whatever its status says:
// it is never listed as unmatched.
func TestUnmatchedSkipsItemsWithTMDBID(t *testing.T) {
	e := newEnv(t)
	stuck, _ := e.movie("Stuck", probeH264, "")
	open, _ := e.movie("Open", probeH264, "")
	if _, err := e.db.Exec(`UPDATE items SET status = 'unrecognized', tmdb_id = CASE id WHEN ? THEN 42 END WHERE id IN (?, ?)`, stuck, stuck, open); err != nil {
		t.Fatal(err)
	}
	list := decodeBody[[]struct {
		ID int64 `json:"id"`
	}](t, e.adminDo("GET", "/unmatched", nil))
	if len(list) != 1 || list[0].ID != open {
		t.Fatalf("unmatched = %+v, want only item %d", list, open)
	}
}

// The first setup also creates a profile for the administrator, named as
// they typed their username, in household 1: no age limit, no PIN.
func TestSetupCreatesProfile(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "POST", "/admin/api/v1/setup",
		map[string]string{"serverName": "Yomi", "username": " Jesse ", "password": "secret-password"})
	wantStatus(t, w, http.StatusCreated)
	e.adminCookie = cookieFrom(t, w)
	ps := decodeBody[[]adminProfileJSON](t, e.adminDo("GET", "/profiles", nil))
	if len(ps) != 1 {
		t.Fatalf("profiles = %+v", ps)
	}
	if p := ps[0]; p.Name != "Jesse" || p.Color != defaultColor || p.HasPin || p.HouseholdID != 1 || p.MaxAge != nil {
		t.Fatalf("profile = %+v", p)
	}
	// A refused second setup adds none.
	wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("another-password")), http.StatusConflict)
	if ps := decodeBody[[]adminProfileJSON](t, e.adminDo("GET", "/profiles", nil)); len(ps) != 1 {
		t.Fatalf("profiles after a second setup = %+v", ps)
	}
}

// A manual match that makes two movies share a TMDB id merges them in the
// same request.
func TestAssignMergesVersions(t *testing.T) {
	e := newEnv(t)
	a, _ := e.movie("Alpha", probeH264, "")
	b, _ := e.movie("Alpha 4K", probeH264, "")
	e.db.Exec(`UPDATE items SET tmdb_id = 5, status = 'ok' WHERE id IN (?, ?)`, a, b)
	wantStatus(t, e.adminDo("POST", "/items/"+itoa(b)+"/assign", map[string]int{"tmdbId": 5}), http.StatusNoContent)
	var items, files int
	e.db.QueryRow(`SELECT COUNT(*) FROM items WHERE kind = 'movie'`).Scan(&items)
	e.db.QueryRow(`SELECT COUNT(*) FROM files WHERE item_id = ?`, a).Scan(&files)
	if items != 1 || files != 2 {
		t.Fatalf("items = %d, files on survivor = %d", items, files)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'versions_merged' AND item_id = ?`, a).Scan(&n)
	if n != 1 {
		t.Fatalf("versions_merged events = %d", n)
	}
}
