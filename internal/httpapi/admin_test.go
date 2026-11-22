package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

func TestPasswordIterationsDefault(t *testing.T) {
	if defaultPasswordIterations != 600000 {
		t.Fatalf("PBKDF2 iterations = %d, want 600000", defaultPasswordIterations)
	}
	h, err := hashPassword("secret-password")
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword(h, "secret-password") || checkPassword(h, "other-password") {
		t.Fatal("password check is wrong")
	}
	if strings.Contains(h, "secret") {
		t.Fatal("password stored readably")
	}
}

func TestSetupWorksOnlyOnce(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
	if decodeBody[map[string]bool](t, w)["needed"] != true {
		t.Fatal("setup must be needed")
	}
	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "short"})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "password_too_short")

	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "secret-password"})
	wantStatus(t, w, http.StatusNoContent)
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin" || c.MaxAge != 30*24*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(c)), 200)

	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "yet-another-password"})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "already_set_up")
	// The original password stays valid.
	w = e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "yet-another-password"})
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, "wrong_password")
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "secret-password"}), http.StatusNoContent)
}

func TestTVTokensGiveNoAdminAccess(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	adminProfile := e.profile("Admin", true)
	sesTok := e.selectProfile(devTok, adminProfile)

	for _, tok := range []string{devTok, sesTok} {
		for _, path := range []string{"/status", "/devices", "/profiles", "/settings"} {
			w := e.do(e.admin, "GET", "/admin/api/v1"+path, nil, withBearer(tok))
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s with %s…: status %d, want 401", path, tok[:3], w.Code)
			}
		}
		// Pasted as a cookie too: no valid admin session.
		w := e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(&http.Cookie{Name: adminCookie, Value: tok}))
		wantStatus(t, w, http.StatusUnauthorized)
		wantError(t, w, "admin_unauthorized")
		w = e.do(e.admin, "POST", "/admin/api/v1/devices/claim", map[string]string{"code": "ABCDEF"}, withBearer(tok))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	// The TV API does not know the admin routes.
	wantStatus(t, e.do(e.tv, "GET", "/admin/api/v1/status", nil, withBearer(sesTok)), http.StatusNotFound)
	// No CORS on the admin API.
	w := e.do(e.admin, "GET", "/admin/api/v1/status", nil)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("the admin API must not send CORS headers")
	}
}

func TestAdminChangesRequireJSON(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	w := e.do(e.admin, "POST", "/admin/api/v1/profiles", nil, withCookie(e.adminCookie),
		withHeader("Content-Type", "application/x-www-form-urlencoded"))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
	wantError(t, w, "json_required")
	w = e.do(e.admin, "DELETE", "/admin/api/v1/devices/1", nil, withCookie(e.adminCookie))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
}

func TestLoginRateLimitAndLogout(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	ip := withRemote("192.168.1.77:1")
	for range 5 {
		wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "wrong-wrong-wrong"}, ip), http.StatusUnauthorized)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "secret-password"}, ip)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")

	w = e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "secret-password"}, withRemote("192.168.1.78:1"))
	wantStatus(t, w, http.StatusNoContent)
	c := cookieFrom(t, w)
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/logout", map[string]string{}, withCookie(c)), http.StatusNoContent)
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(c)), http.StatusUnauthorized)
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
	if len(e.scanner.scanned) != 1 || e.scanner.scanned[0] != e.lib || e.matcher.enriched != 1 {
		t.Fatalf("scanned %v, enriched %d", e.scanner.scanned, e.matcher.enriched)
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
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(devTok)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusUnauthorized)
	if len(e.player.stopped) != 1 {
		t.Fatal("playback session of a removed device still running")
	}
}

func TestProfilesCRUD(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": " Anna ", "color": "#F2B544"})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[profileJSON](t, w)
	if p.Name != "Anna" || !p.IsAdmin {
		t.Fatalf("first profile = %+v (must be admin)", p)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bob"})
	if decodeBody[profileJSON](t, w).IsAdmin {
		t.Fatal("second profile is not an admin")
	}
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"name": ""}, "invalid_profile_name"},
		{map[string]any{"color": "#FFFFFF"}, "profile_name_required"},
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
	if s.ServerName != "Home" || s.Language != "en-US" || s.TMDBKeySource != "own" {
		t.Fatalf("settings = %+v", s)
	}
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"language": "Dutch"}, "invalid_language"},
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
	// The server name appears on the TV.
	devTok := e.pair("Tv")
	w = e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(devTok))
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
	for _, want := range []string{`"kind":"vaapi"`, `"itemTitle":"Alpha"`, `"profileName":"Anna"`, `"hostname":"abc.s.yomi.watch"`} {
		if !strings.Contains(body, want) {
			t.Errorf("status lacks %s: %s", want, body)
		}
	}
}
