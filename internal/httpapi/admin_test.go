package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flowan/yomi-server/internal/connect"
	"github.com/flowan/yomi-server/internal/tmdb"
)

func TestPasswordIterationsDefault(t *testing.T) {
	if defaultPasswordIterations != 600000 {
		t.Fatalf("PBKDF2-iteraties = %d, wil 600000", defaultPasswordIterations)
	}
	h, err := hashPassword("geheim-wachtwoord")
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword(h, "geheim-wachtwoord") || checkPassword(h, "ander-wachtwoord") {
		t.Fatal("wachtwoordcontrole klopt niet")
	}
	if strings.Contains(h, "geheim") {
		t.Fatal("wachtwoord leesbaar opgeslagen")
	}
}

func TestSetupWorksOnlyOnce(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.admin, "GET", "/admin/api/v1/setup", nil)
	if decodeBody[map[string]bool](t, w)["needed"] != true {
		t.Fatal("setup moet nodig zijn")
	}
	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "kort"})
	wantStatus(t, w, http.StatusBadRequest)
	wantFout(t, w)

	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "geheim-wachtwoord"})
	wantStatus(t, w, http.StatusNoContent)
	c := cookieFrom(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin" || c.MaxAge != 30*24*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(c)), 200)

	w = e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "nog-een-wachtwoord"})
	wantStatus(t, w, http.StatusConflict)
	wantFout(t, w)
	// Het oorspronkelijke wachtwoord blijft gelden.
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "nog-een-wachtwoord"}), http.StatusUnauthorized)
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "geheim-wachtwoord"}), http.StatusNoContent)
}

func TestTVTokensGiveNoAdminAccess(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	adminProfile := e.profile("Beheerder", true)
	sesTok := e.selectProfile(devTok, adminProfile)

	for _, tok := range []string{devTok, sesTok} {
		for _, path := range []string{"/status", "/devices", "/profiles", "/settings"} {
			w := e.do(e.admin, "GET", "/admin/api/v1"+path, nil, withBearer(tok))
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s met %s…: status %d, wil 401", path, tok[:3], w.Code)
			}
		}
		// Ook als cookie geplakt: geen geldige beheersessie.
		w := e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(&http.Cookie{Name: adminCookie, Value: tok}))
		wantStatus(t, w, http.StatusUnauthorized)
		w = e.do(e.admin, "POST", "/admin/api/v1/devices/claim", map[string]string{"code": "ABCDEF"}, withBearer(tok))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	// De tv-API kent de beheerroutes niet.
	wantStatus(t, e.do(e.tv, "GET", "/admin/api/v1/status", nil, withBearer(sesTok)), http.StatusNotFound)
	// Geen CORS op de beheer-API.
	w := e.do(e.admin, "GET", "/admin/api/v1/status", nil)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("beheer-API mag geen CORS-headers sturen")
	}
}

func TestAdminChangesRequireJSON(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	w := e.do(e.admin, "POST", "/admin/api/v1/profiles", nil, withCookie(e.adminCookie),
		withHeader("Content-Type", "application/x-www-form-urlencoded"))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
	wantFout(t, w)
	w = e.do(e.admin, "DELETE", "/admin/api/v1/devices/1", nil, withCookie(e.adminCookie))
	wantStatus(t, w, http.StatusUnsupportedMediaType)
}

func TestLoginRateLimitAndLogout(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	ip := withRemote("192.168.1.77:1")
	for range 5 {
		wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "fout-fout-fout"}, ip), http.StatusUnauthorized)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "geheim-wachtwoord"}, ip)
	wantStatus(t, w, http.StatusTooManyRequests)

	w = e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "geheim-wachtwoord"}, withRemote("192.168.1.78:1"))
	wantStatus(t, w, http.StatusNoContent)
	c := cookieFrom(t, w)
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/logout", map[string]string{}, withCookie(c)), http.StatusNoContent)
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(c)), http.StatusUnauthorized)
}

func TestLibraryPathValidation(t *testing.T) {
	e := newEnv(t)
	for _, d := range []string{"films", "films/actie", "series", "muziek"} {
		os.MkdirAll(filepath.Join(e.media, d), 0o755)
	}
	outside := t.TempDir()
	cases := []struct {
		path string
		code int
	}{
		{outside, http.StatusBadRequest},                                     // buiten MediaDir
		{filepath.Join(e.media, "films", "..", ".."), http.StatusBadRequest}, // via ..
		{filepath.Join(e.media, "films", "actie"), http.StatusBadRequest},    // in bestaande bibliotheek
		{e.media, http.StatusBadRequest},                                     // rond bestaande bibliotheek
		{filepath.Join(e.media, "bestaat-niet"), http.StatusBadRequest},
		{"relatief/pad", http.StatusBadRequest},
		{filepath.Join(e.media, "series"), http.StatusCreated},
	}
	for _, c := range cases {
		w := e.adminDo("POST", "/libraries", map[string]string{"kind": "series", "path": c.path})
		if w.Code != c.code {
			t.Errorf("%s: status %d, wil %d (%s)", c.path, w.Code, c.code, w.Body)
		} else if c.code != http.StatusCreated {
			wantFout(t, w)
		}
	}
	// Symlink binnen MediaDir naar buiten telt als buiten.
	link := filepath.Join(e.media, "link")
	if err := os.Symlink(outside, link); err == nil {
		wantStatus(t, e.adminDo("POST", "/libraries", map[string]string{"kind": "films", "path": link}), http.StatusBadRequest)
	}
	// Bijwerken naar een geneste map mag ook niet.
	w := e.adminDo("PUT", "/libraries/"+itoa(e.lib), map[string]string{"path": filepath.Join(e.media, "series")})
	wantStatus(t, w, http.StatusBadRequest)
	w = e.adminDo("PUT", "/libraries/"+itoa(e.lib), map[string]string{"path": filepath.Join(e.media, "muziek")})
	wantStatus(t, w, 200)
	w = e.adminDo("GET", "/libraries", nil)
	if !strings.Contains(w.Body.String(), "muziek") {
		t.Fatalf("bibliotheken = %s", w.Body)
	}
}

func TestScanRunsInBackgroundThenEnriches(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{})
	wantStatus(t, w, http.StatusAccepted)
	e.api.Wait()
	if len(e.scanner.scanned) != 1 || e.scanner.scanned[0] != e.lib || e.matcher.enriched != 1 {
		t.Fatalf("gescand %v, verrijkt %d", e.scanner.scanned, e.matcher.enriched)
	}
	wantStatus(t, e.adminDo("POST", "/libraries/999/scan", map[string]string{}), http.StatusNotFound)
}

func TestUnmatchedAndAssign(t *testing.T) {
	e := newEnv(t)
	item, _ := e.film("Onbekend", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'niet_herkend' WHERE id = ?`, item)
	w := e.adminDo("GET", "/unmatched", nil)
	if !strings.Contains(w.Body.String(), `"title":"Onbekend"`) || !strings.Contains(w.Body.String(), `"path":"/media/films/Onbekend.mkv"`) {
		t.Fatalf("niet herkend = %s", w.Body)
	}
	wantStatus(t, e.adminDo("POST", "/items/"+itoa(item)+"/assign", map[string]int{"tmdbId": 603}), http.StatusNoContent)
	if len(e.matcher.assigned) != 1 || e.matcher.assigned[0] != [2]int64{item, 603} {
		t.Fatalf("assign = %v", e.matcher.assigned)
	}
	e.matcher.err = &tmdb.APIError{Path: "/movie/1", Status: 404}
	w = e.adminDo("POST", "/items/"+itoa(item)+"/assign", map[string]int{"tmdbId": 1})
	wantStatus(t, w, http.StatusNotFound)
	wantFout(t, w)
}

func TestClaimFallsBackToConnect(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		err  error
		code int
	}{
		{connect.ErrCodeUnknown, http.StatusNotFound},
		{connect.ErrCodeUsed, http.StatusConflict},
		{connect.ErrTooMany, http.StatusTooManyRequests},
		{connect.ErrUnavailable, http.StatusBadGateway},
		{connect.ErrNotRegistered, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		e.connect.claimErr = c.err
		w := e.adminDo("POST", "/devices/claim", map[string]string{"code": "XYZ234"})
		wantStatus(t, w, c.code)
		if f := wantFout(t, w); c.err != connect.ErrCodeUnknown && f != c.err.Error() {
			t.Errorf("fout = %q, wil %q", f, c.err.Error())
		}
	}
	if len(e.connect.claimed) != len(cases) {
		t.Fatalf("Connect.Claim %d keer aangeroepen", len(e.connect.claimed))
	}
}

func TestDevicesListAndRemove(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	w := e.adminDo("GET", "/devices", nil)
	devs := decodeBody[[]struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}](t, w)
	if len(devs) != 1 || devs[0].Name != "Woonkamer" {
		t.Fatalf("apparaten = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", "/devices/"+itoa(devs[0].ID), nil), http.StatusNoContent)
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(devTok)), http.StatusUnauthorized)
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(sesTok)), http.StatusUnauthorized)
	if len(e.player.stopped) != 1 {
		t.Fatal("afspeelsessie van verwijderd apparaat loopt nog")
	}
}

func TestProfilesCRUD(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": " Anna ", "color": "#F2B544"})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[profileJSON](t, w)
	if p.Name != "Anna" || !p.IsAdmin {
		t.Fatalf("eerste profiel = %+v (moet beheerder zijn)", p)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bob"})
	if decodeBody[profileJSON](t, w).IsAdmin {
		t.Fatal("tweede profiel is geen beheerder")
	}
	wantStatus(t, e.adminDo("POST", "/profiles", map[string]any{"name": ""}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("POST", "/profiles", map[string]any{"name": "X", "color": "rood"}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"name": "Anna B"}), http.StatusNoContent)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID)+"/pin", map[string]any{"pin": "12a4"}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p.ID)+"/pin", nil), http.StatusNoContent)
	w = e.adminDo("GET", "/profiles", nil)
	if !strings.Contains(w.Body.String(), `"name":"Anna B"`) {
		t.Fatalf("profielen = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p.ID), nil), http.StatusNoContent)
	wantStatus(t, e.adminDo("DELETE", "/profiles/"+itoa(p.ID), nil), http.StatusNotFound)
}

func TestSettingsAndTMDBKey(t *testing.T) {
	e := newEnv(t)
	if k := e.api.TMDBKey(); k != "ingebouwd" {
		t.Fatalf("zonder sleutels = %q", k)
	}
	e.connect.key = "van-connect"
	if k := e.api.TMDBKey(); k != "van-connect" {
		t.Fatalf("connect = %q", k)
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"serverName": "Thuis", "language": "en-US", "tmdbKey": "eigen-sleutel"})
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "eigen-sleutel") {
		t.Fatal("TMDB-sleutel mag niet terugkomen")
	}
	if k := e.api.TMDBKey(); k != "eigen-sleutel" {
		t.Fatalf("eigen = %q", k)
	}
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.ServerName != "Thuis" || s.Language != "en-US" || s.TMDBKeySource != "eigen" {
		t.Fatalf("instellingen = %+v", s)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"language": "Nederlands"}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "http://onveilig.nl"}), http.StatusBadRequest)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "https://media.example.nl"}), 200)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"tmdbKey": ""}), 200)
	if k := e.api.TMDBKey(); k != "van-connect" {
		t.Fatalf("na wissen = %q", k)
	}
	// Servernaam verschijnt op de tv.
	devTok := e.pair("Tv")
	w = e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(devTok))
	if !strings.Contains(w.Body.String(), `"name":"Thuis"`) {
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
		t.Fatalf("niet opgeslagen: %q", saved)
	}
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	w = e.adminDo("GET", "/status", nil)
	wantStatus(t, w, 200)
	body := w.Body.String()
	for _, want := range []string{`"kind":"vaapi"`, `"itemTitle":"Alpha"`, `"profileName":"Anna"`, `"hostname":"abc.s.yomi.watch"`} {
		if !strings.Contains(body, want) {
			t.Errorf("status mist %s: %s", want, body)
		}
	}
}
