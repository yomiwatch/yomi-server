package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/events"
)

func TestPNAPreflightOnStreamURL(t *testing.T) {
	e := newEnv(t)
	r := e.do(e.h, "OPTIONS", "/api/v1/stream/ys_x/sessa/index.m3u8", nil,
		withHeader("Origin", "https://app.yomi.watch"),
		withHeader("Access-Control-Request-Method", "GET"),
		withHeader("Access-Control-Request-Private-Network", "true"))
	wantStatus(t, r, http.StatusNoContent)
	want := map[string]string{
		"Access-Control-Allow-Origin":          "*",
		"Access-Control-Allow-Methods":         "GET, POST, PUT, DELETE, OPTIONS",
		"Access-Control-Allow-Headers":         "authorization, content-type",
		"Access-Control-Allow-Private-Network": "true",
		"Access-Control-Max-Age":               "600",
	}
	for k, v := range want {
		if got := r.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	// An ordinary response (an error here) has Allow-Origin too.
	w := e.do(e.h, "GET", "/api/v1/home", nil)
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("Access-Control-Allow-Origin missing on an ordinary response")
	}
}

func TestWithoutTokenIs401(t *testing.T) {
	e := newEnv(t)
	_, _, _ = e.tvSession()
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/server"},
		{"PUT", "/api/v1/capabilities"},
		{"POST", "/api/v1/profiles/1/select"},
		{"GET", "/api/v1/home"},
		{"GET", "/api/v1/items?kind=movie"},
		{"GET", "/api/v1/items/1"},
		{"GET", "/api/v1/search?q=a"},
		{"GET", "/api/v1/favorites"},
		{"PUT", "/api/v1/progress/1"},
		{"PUT", "/api/v1/watched/1"},
		{"POST", "/api/v1/play"},
		{"DELETE", "/api/v1/play/sessa"},
	} {
		w := e.do(e.h, c.method, c.path, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", c.method, c.path, w.Code)
			continue
		}
		wantError(t, w, "unauthorized")
	}
	// Stream and subtitle URLs carry a session key instead of a token: a
	// wrong one is an unknown session.
	for _, p := range []string{"/api/v1/stream/invalid/sessa/index.m3u8", "/api/v1/stream/invalid/sessa/subtitles/2.vtt"} {
		w := e.do(e.h, "GET", p, nil)
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "session_not_found")
	}
}

func TestFullFlowLocalCodeClaimExchangeSelectHome(t *testing.T) {
	e := newEnv(t)
	e.movie("Alpha", probeH264, "")
	pid := e.profile("Anna")

	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Living room"})
	wantStatus(t, w, 200)
	req := decodeBody[map[string]string](t, w)
	if len(req["code"]) != 6 || req["expiresAt"] == "" {
		t.Fatalf("request = %v", req)
	}
	// Before approval the TV cannot exchange the code.
	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": req["code"]})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_pairing_code")

	w = e.adminDo("POST", "/devices/claim", map[string]string{"code": req["code"]})
	wantStatus(t, w, 200)
	if src := decodeBody[map[string]string](t, w)["source"]; src != "local" {
		t.Fatalf("source = %q", src)
	}
	if len(e.connect.claimed) != 0 {
		t.Fatal("a local code must not go to Yomi Connect")
	}

	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": req["code"], "deviceName": "Living room"})
	wantStatus(t, w, 200)
	devTok := decodeBody[map[string]string](t, w)["deviceToken"]
	if !strings.HasPrefix(devTok, "yd_") {
		t.Fatalf("deviceToken = %q", devTok)
	}

	w = e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok))
	wantStatus(t, w, 200)
	srv := decodeBody[struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		Profiles []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			HasPin bool   `json:"hasPin"`
		} `json:"profiles"`
	}](t, w)
	if srv.Name != "Yomi" || srv.Version != "1.2.3" || len(srv.Profiles) != 1 || srv.Profiles[0].ID != pid {
		t.Fatalf("server = %+v", srv)
	}
	// A device token gives no access to the library yet.
	wantStatus(t, e.do(e.h, "GET", "/api/v1/home", nil, withBearer(devTok)), http.StatusUnauthorized)

	sesTok := e.selectProfile(devTok, pid)
	w = e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	h := decodeBody[struct {
		ContinueWatching []map[string]any `json:"continueWatching"`
		RecentlyAdded    []map[string]any `json:"recentlyAdded"`
	}](t, w)
	if len(h.RecentlyAdded) != 1 || h.RecentlyAdded[0]["title"] != "Alpha" || h.RecentlyAdded[0]["kind"] != "movie" || h.ContinueWatching == nil {
		t.Fatalf("home = %s", w.Body)
	}
}

func TestSelectProfileWithPIN(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	pid := e.profile("Child")
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(pid)+"/pin", map[string]string{"pin": "1234"}), http.StatusNoContent)
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "0000"}, withBearer(devTok))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "wrong_pin")
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "1234"}, withBearer(devTok))
	wantStatus(t, w, 200)
	w = e.do(e.h, "POST", "/api/v1/profiles/999/select", map[string]string{}, withBearer(devTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
}

func TestDeviceRequestRateLimitedPerIP(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098) // the request with X-Forwarded-For counts as outside
	for i := range 5 {
		wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:"+itoa(int64(1000+i)))), 200)
	}
	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:2000"))
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
	// Another IP: simply allowed; X-Forwarded-For does not help without a custom URL.
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.8:1")), 200)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("10.0.0.7:3"), withHeader("X-Forwarded-For", "1.2.3.4"), withTLS), http.StatusTooManyRequests)
	// Allowed again after a minute.
	e.clock.add(61e9)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:4")), 200)
}

func TestExchangeUsesRemoteAddrNotForwardedFor(t *testing.T) {
	e := newEnv(t)
	// X-Forwarded-For from an untrusted peer counts as outside: internet
	// access on and https, so the requests reach the limit.
	e.internetOn(8098)
	bad := map[string]string{"code": "AAAAAA"}
	for i := range 10 {
		w := e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
			withRemote("10.1.1.1:5"), withHeader("X-Forwarded-For", "172.16.0."+itoa(int64(i))), withTLS)
		wantStatus(t, w, http.StatusBadRequest)
	}
	w := e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
		withRemote("10.1.1.1:5"), withHeader("X-Forwarded-For", "172.16.0.99"), withTLS)
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, "rate_limited")
}

func TestExchangeTrustsLastForwardedHopWithCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	bad := map[string]string{"code": "AAAAAA"}
	// Behind the own proxy (which passes the original Host): every client
	// IP has its own limit.
	for i := range 12 {
		w := e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
			withRemote("172.18.0.2:5"), withHost("media.example.com"), withHeader("X-Forwarded-For", "192.168.1."+itoa(int64(i))))
		wantStatus(t, w, http.StatusBadRequest)
	}
	// A made-up first element does not count: only the last one (from the proxy).
	for i := range 10 {
		e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
			withRemote("172.18.0.2:5"), withHost("media.example.com"), withHeader("X-Forwarded-For", "6.6.6."+itoa(int64(i))+", 192.168.1.200"))
	}
	w := e.do(e.h, "POST", "/api/v1/devices/exchange", bad,
		withRemote("172.18.0.2:5"), withHost("media.example.com"), withHeader("X-Forwarded-For", "7.7.7.7, 192.168.1.200"))
	wantStatus(t, w, http.StatusTooManyRequests)
}

func TestExchangeEmptyDeviceNameDefaultsToTv(t *testing.T) {
	e := newEnv(t)
	e.connect.claimErr = nil
	// Code from Yomi Connect: without a name.
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]string{"code": "BCDEFG"}), 200)
	if len(e.connect.claimed) != 1 {
		t.Fatal("an unknown local code must go to Yomi Connect")
	}
	w := e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": "BCDEFG"})
	wantStatus(t, w, 200)
	// Local request without a name.
	w = e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{})
	code := decodeBody[map[string]string](t, w)["code"]
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]string{"code": code}), 200)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": code}), 200)

	rows, err := e.db.Query(`SELECT name FROM devices WHERE kind = 'tv' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		rows.Scan(&name)
		if name != "Tv" {
			t.Errorf("device name = %q, want Tv", name)
		}
		n++
	}
	if n != 2 {
		t.Fatalf("%d devices", n)
	}
}

func TestCapabilitiesAreNormalized(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	w := e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{
		"video": []string{" H264 ", "AVC", "VP9"}, "audio": []string{"AAC", "E-AC-3", "aac"}, "hdr10": false, "maxWidth": 1920,
	}, withBearer(devTok))
	wantStatus(t, w, 200)
	var stored string
	e.db.QueryRow(`SELECT capabilities_json FROM devices WHERE kind = 'tv'`).Scan(&stored)
	if !strings.Contains(stored, `"video":["h264","vp9"]`) || !strings.Contains(stored, `"audio":["aac","eac3"]`) {
		t.Fatalf("stored = %s", stored)
	}
	// The stored capabilities apply when playing: this TV cannot do HEVC.
	item, _ := e.movie("Hevc", probeHEVC, "")
	w = e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, 200)
	if d := e.player.lastCall(t).d; d.Method != "video" {
		t.Fatalf("method = %q, want video", d.Method)
	}
}

func TestProgressAt90PercentMarksWatched(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	path := "/api/v1/progress/" + itoa(item)

	wantStatus(t, e.do(e.h, "PUT", path, map[string]float64{"positionS": 1200, "durationS": 6000}, withBearer(sesTok)), http.StatusNoContent)
	home := func() []map[string]any {
		w := e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok))
		wantStatus(t, w, 200)
		return decodeBody[struct {
			V []map[string]any `json:"continueWatching"`
		}](t, w).V
	}
	if v := home(); len(v) != 1 {
		t.Fatalf("continueWatching after 20%% = %v", v)
	}
	wantStatus(t, e.do(e.h, "PUT", path, map[string]float64{"positionS": 5450, "durationS": 6000}, withBearer(sesTok)), http.StatusNoContent)
	if v := home(); len(v) != 0 {
		t.Fatalf("watched item still in continueWatching: %v", v)
	}
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	d := decodeBody[struct {
		Progress struct {
			Watched bool `json:"watched"`
		} `json:"progress"`
	}](t, w)
	if !d.Progress.Watched {
		t.Fatalf("not watched: %s", w.Body)
	}
	w = e.do(e.h, "PUT", path, map[string]float64{"positionS": 10, "durationS": 0}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_progress")
}

func TestItemSegmentsAndWatchedAtCredits(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, file := e.movie("Alpha", probeH264, "")
	if _, err := e.db.Exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, 'chapters', 'credits', 3500, NULL, 1)`, file); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/progress/"+itoa(item), map[string]float64{"positionS": 3600, "durationS": 6000}, withBearer(sesTok)), http.StatusNoContent)
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	d := decodeBody[struct {
		Segments []struct {
			Kind string   `json:"kind"`
			End  *float64 `json:"endS"`
			Auto bool     `json:"auto"`
		} `json:"segments"`
		Progress struct {
			Watched bool `json:"watched"`
		} `json:"progress"`
	}](t, w)
	if len(d.Segments) != 1 || d.Segments[0].Kind != "credits" || d.Segments[0].End != nil || !d.Segments[0].Auto || !d.Progress.Watched {
		t.Fatalf("detail = %s", w.Body)
	}
}

func TestCatalogRoutes(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	a, _ := e.movie("Alpha", probeH264, "")
	e.movie("Bravo", probeH264, "")
	w := e.do(e.h, "GET", "/api/v1/items?kind=movie&sort=title&limit=1", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	l := decodeBody[struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	}](t, w)
	if l.Total != 2 || len(l.Items) != 1 || l.Items[0]["title"] != "Alpha" {
		t.Fatalf("overview = %s", w.Body)
	}
	// The old Dutch values (film, titel, nietGezien) are rejected now.
	for _, q := range []string{"kind=book", "kind=film", "kind=movie&sort=titel", "kind=movie&filter=nietGezien"} {
		w = e.do(e.h, "GET", "/api/v1/items?"+q, nil, withBearer(sesTok))
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_query")
	}
	w = e.do(e.h, "GET", "/api/v1/items?kind=movie&offset=-1", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_paging")
	w = e.do(e.h, "GET", "/api/v1/items/999", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")

	w = e.do(e.h, "GET", "/api/v1/search?q=brav", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	if s := decodeBody[struct {
		Items []map[string]any `json:"items"`
	}](t, w); len(s.Items) != 1 || s.Items[0]["title"] != "Bravo" {
		t.Fatalf("search = %s", w.Body)
	}

	wantStatus(t, e.do(e.h, "PUT", "/api/v1/favorites/"+itoa(a), nil, withBearer(sesTok)), http.StatusNoContent)
	w = e.do(e.h, "GET", "/api/v1/favorites", nil, withBearer(sesTok))
	if !strings.Contains(w.Body.String(), `"title":"Alpha"`) {
		t.Fatalf("favourites = %s", w.Body)
	}
	wantStatus(t, e.do(e.h, "DELETE", "/api/v1/favorites/"+itoa(a), nil, withBearer(sesTok)), http.StatusNoContent)
	w = e.do(e.h, "GET", "/api/v1/favorites", nil, withBearer(sesTok))
	if strings.Contains(w.Body.String(), "Alpha") {
		t.Fatalf("favourite not removed: %s", w.Body)
	}
}

func TestImagesHeaders(t *testing.T) {
	e := newEnv(t)
	jpg := strings.Repeat("a", 32)
	svg := strings.Repeat("b", 32)
	os.WriteFile(filepath.Join(e.images, jpg+".jpg"), []byte("\xff\xd8\xffjpeg"), 0o644)
	os.WriteFile(filepath.Join(e.images, svg+".svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0o644)

	for key, ct := range map[string]string{jpg: "image/jpeg", svg: "image/svg+xml"} {
		w := e.do(e.h, "GET", "/api/v1/images/"+key, nil)
		wantStatus(t, w, 200)
		h := w.Header()
		if h.Get("Content-Type") != ct || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != "sandbox" || h.Get("Cache-Control") != "max-age=86400" ||
			h.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: headers = %v", ct, h)
		}
	}
	w := e.do(e.h, "GET", "/api/v1/images/"+strings.Repeat("c", 32), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "image_not_found")
}

func TestImagesWidthServesWebP(t *testing.T) {
	e := newEnv(t)
	key := strings.Repeat("a", 32)
	svg := strings.Repeat("b", 32)
	for name, body := range map[string]string{
		key + ".jpg": "original", key + ".w960.webp": "webp960", key + ".w1920.webp": "webp1920",
		svg + ".svg": "<svg/>",
	} {
		os.WriteFile(filepath.Join(e.images, name), []byte(body), 0o644)
	}
	const day, short = "max-age=86400", "max-age=300"
	for _, c := range []struct {
		query, body, ct, cache string
	}{
		{"", "original", "image/jpeg", day},
		{"?w=960", "webp960", "image/webp", day},
		{"?w=1920", "webp1920", "image/webp", day},
		{"?w=360", "webp960", "image/webp", day},   // nearest larger
		{"?w=1000", "webp1920", "image/webp", day}, // nearest larger
		// No larger version (or not made yet): the original, cached
		// briefly, so the WebP is picked up once it exists.
		{"?w=3840", "original", "image/jpeg", short},
		{"?w=abc", "original", "image/jpeg", day}, // not a width
		{"?w=0", "original", "image/jpeg", day},
		{"?w=-5", "original", "image/jpeg", day},
	} {
		w := e.do(e.h, "GET", "/api/v1/images/"+key+c.query, nil)
		wantStatus(t, w, 200)
		h := w.Header()
		if w.Body.String() != c.body || h.Get("Content-Type") != c.ct || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != "sandbox" || h.Get("Cache-Control") != c.cache {
			t.Errorf("%q: body %q, headers %v", c.query, w.Body, h)
		}
	}
	// An SVG has no WebP versions: always the original.
	w := e.do(e.h, "GET", "/api/v1/images/"+svg+"?w=300", nil)
	wantStatus(t, w, 200)
	if w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("svg: %v", w.Header())
	}
	// An unknown key stays 404, also with a width.
	w = e.do(e.h, "GET", "/api/v1/images/"+strings.Repeat("c", 32)+"?w=960", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "image_not_found")
}

func TestPINLockIsAnEvent(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	pid := e.profile("Child")
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(pid)+"/pin", map[string]string{"pin": "1234"}), http.StatusNoContent)
	for i := range 5 {
		w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "0000"}, withBearer(devTok))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, "wrong_pin")
		if n := len(e.eventsOf(events.KindPINLocked)); n != 0 && i < 4 {
			t.Fatalf("event after %d wrong PINs", i+1)
		}
	}
	evs := e.eventsOf(events.KindPINLocked)
	if len(evs) != 1 || evs[0].Data["profile"] != "Child" || evs[0].Data["device"] != "Tv" || evs[0].DeviceID == nil {
		t.Fatalf("pin_locked events = %+v", evs)
	}
	// The first lock lasts a minute.
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "1234"}, withBearer(devTok))
	wantStatus(t, w, http.StatusTooManyRequests)
	e.clock.add(time.Minute)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "1234"}, withBearer(devTok)), 200)
}

func TestWebAppServedUnderWeb(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/web/", nil)
	wantStatus(t, w, http.StatusOK)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("Content-Type = %q", w.Header().Get("Content-Type"))
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"media-src 'self' blob:", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if v := w.Header().Get("Access-Control-Allow-Origin"); v != "" {
		t.Errorf("Access-Control-Allow-Origin = %q", v)
	}
}

func TestWebAppDeepLinks(t *testing.T) {
	e := newEnv(t)
	index := e.do(e.h, "GET", "/web/", nil).Body.String()
	for _, p := range []string{"/web/invite/abc_DEF-1", "/web/password/x", "/web/title/12", "/web/account/household"} {
		w := e.do(e.h, "GET", p, nil)
		wantStatus(t, w, http.StatusOK)
		if w.Body.String() != index {
			t.Errorf("%s: not the index page", p)
		}
	}
}

func TestUnknownAPIPathStaysJSON404(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/api/v1/nope", nil)
	wantStatus(t, w, http.StatusNotFound)
	if !strings.Contains(w.Body.String(), `"code":"not_found"`) && !strings.Contains(w.Body.String(), `"code": "not_found"`) {
		t.Errorf("body = %q", w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("Access-Control-Allow-Origin missing")
	}
}

func TestWebAppRejectsPost(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.do(e.h, "POST", "/", nil), http.StatusMethodNotAllowed)
}

func TestServerInfoReportsLock(t *testing.T) {
	f := newPairFixture(t)
	tok := f.e.pairIn("TV", f.a)
	lockOf := func() (any, bool) {
		w := f.e.do(f.e.h, "GET", "/api/v1/server", nil, withBearer(tok))
		wantStatus(t, w, http.StatusOK)
		v, ok := decodeBody[map[string]any](t, w)["lockedProfileId"]
		return v, ok
	}
	if v, ok := lockOf(); !ok || v != nil {
		t.Fatalf("unlocked: lockedProfileId = %v (present %v), want null", v, ok)
	}
	wantStatus(t, f.e.lock(f.e.deviceID(tok), f.tom), http.StatusOK)
	if v, _ := lockOf(); v != float64(f.tom) {
		t.Fatalf("locked: lockedProfileId = %v, want %d", v, f.tom)
	}
}
