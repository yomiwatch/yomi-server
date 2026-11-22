package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPNAPreflightOnStreamURL(t *testing.T) {
	e := newEnv(t)
	r := e.do(e.tv, "OPTIONS", "/api/v1/stream/ys_x/sessa/index.m3u8", nil,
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
			t.Errorf("%s = %q, wil %q", k, got, v)
		}
	}
	// Ook een gewoon antwoord (hier een fout) heeft Allow-Origin.
	w := e.do(e.tv, "GET", "/api/v1/home", nil)
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("Access-Control-Allow-Origin ontbreekt op een gewoon antwoord")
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
		{"GET", "/api/v1/items?kind=film"},
		{"GET", "/api/v1/items/1"},
		{"GET", "/api/v1/search?q=a"},
		{"GET", "/api/v1/favorites"},
		{"PUT", "/api/v1/progress/1"},
		{"POST", "/api/v1/play"},
		{"DELETE", "/api/v1/play/sessa"},
		{"GET", "/api/v1/stream/ongeldig/sessa/index.m3u8"},
		{"GET", "/api/v1/subtitles/1/2.vtt"},
	} {
		w := e.do(e.tv, c.method, c.path, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, wil 401", c.method, c.path, w.Code)
			continue
		}
		wantFout(t, w)
	}
}

func TestFullFlowLocalCodeClaimExchangeSelectHome(t *testing.T) {
	e := newEnv(t)
	e.film("Alpha", probeH264, "")
	pid := e.profile("Anna", false)

	w := e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Woonkamer"})
	wantStatus(t, w, 200)
	req := decodeBody[map[string]string](t, w)
	if len(req["code"]) != 6 || req["expiresAt"] == "" {
		t.Fatalf("aanvraag = %v", req)
	}
	// Vóór goedkeuring kan de tv de code niet inruilen.
	w = e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": req["code"]})
	wantStatus(t, w, http.StatusBadRequest)

	w = e.adminDo("POST", "/devices/claim", map[string]string{"code": req["code"]})
	wantStatus(t, w, 200)
	if src := decodeBody[map[string]string](t, w)["source"]; src != "lokaal" {
		t.Fatalf("source = %q", src)
	}
	if len(e.connect.claimed) != 0 {
		t.Fatal("lokale code mag niet naar Yomi Connect")
	}

	w = e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": req["code"], "deviceName": "Woonkamer"})
	wantStatus(t, w, 200)
	devTok := decodeBody[map[string]string](t, w)["deviceToken"]
	if !strings.HasPrefix(devTok, "yd_") {
		t.Fatalf("deviceToken = %q", devTok)
	}

	w = e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(devTok))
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
	// Een apparaattoken geeft nog geen toegang tot de bibliotheek.
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(devTok)), http.StatusUnauthorized)

	sesTok := e.selectProfile(devTok, pid)
	w = e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	h := decodeBody[struct {
		VerderKijken     []map[string]any `json:"verderKijken"`
		RecentToegevoegd []map[string]any `json:"recentToegevoegd"`
	}](t, w)
	if len(h.RecentToegevoegd) != 1 || h.RecentToegevoegd[0]["title"] != "Alpha" || h.VerderKijken == nil {
		t.Fatalf("home = %s", w.Body)
	}
}

func TestSelectProfileWithPIN(t *testing.T) {
	e := newEnv(t)
	devTok := e.pair("Tv")
	pid := e.profile("Kind", false)
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(pid)+"/pin", map[string]string{"pin": "1234"}), http.StatusNoContent)
	w := e.do(e.tv, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "0000"}, withBearer(devTok))
	wantStatus(t, w, http.StatusForbidden)
	wantFout(t, w)
	w = e.do(e.tv, "POST", "/api/v1/profiles/"+itoa(pid)+"/select", map[string]string{"pin": "1234"}, withBearer(devTok))
	wantStatus(t, w, 200)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/profiles/999/select", map[string]string{}, withBearer(devTok)), http.StatusNotFound)
}

func TestDeviceRequestRateLimitedPerIP(t *testing.T) {
	e := newEnv(t)
	for i := range 5 {
		wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:"+itoa(int64(1000+i)))), 200)
	}
	w := e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:2000"))
	wantStatus(t, w, http.StatusTooManyRequests)
	wantFout(t, w)
	// Ander IP: gewoon toegestaan; X-Forwarded-For helpt niet zonder eigen adres.
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.8:1")), 200)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("10.0.0.7:3"), withHeader("X-Forwarded-For", "1.2.3.4")), http.StatusTooManyRequests)
	// Na een minuut weer toegestaan.
	e.clock.add(61e9)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{}, withRemote("10.0.0.7:4")), 200)
}

func TestExchangeUsesRemoteAddrNotForwardedFor(t *testing.T) {
	e := newEnv(t)
	bad := map[string]string{"code": "AAAAAA"}
	for i := range 10 {
		w := e.do(e.tv, "POST", "/api/v1/devices/exchange", bad,
			withRemote("10.1.1.1:5"), withHeader("X-Forwarded-For", "172.16.0."+itoa(int64(i))))
		wantStatus(t, w, http.StatusBadRequest)
	}
	w := e.do(e.tv, "POST", "/api/v1/devices/exchange", bad,
		withRemote("10.1.1.1:5"), withHeader("X-Forwarded-For", "172.16.0.99"))
	wantStatus(t, w, http.StatusTooManyRequests)
}

func TestExchangeTrustsLastForwardedHopWithCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.nl" })
	bad := map[string]string{"code": "AAAAAA"}
	// Achter de eigen proxy: elk eigen client-IP heeft een eigen limiet.
	for i := range 12 {
		w := e.do(e.tv, "POST", "/api/v1/devices/exchange", bad,
			withRemote("172.18.0.2:5"), withHeader("X-Forwarded-For", "192.168.1."+itoa(int64(i))))
		wantStatus(t, w, http.StatusBadRequest)
	}
	// Een verzonnen eerste element telt niet: alleen het laatste (van de proxy).
	for i := range 10 {
		e.do(e.tv, "POST", "/api/v1/devices/exchange", bad,
			withRemote("172.18.0.2:5"), withHeader("X-Forwarded-For", "6.6.6."+itoa(int64(i))+", 192.168.1.200"))
	}
	w := e.do(e.tv, "POST", "/api/v1/devices/exchange", bad,
		withRemote("172.18.0.2:5"), withHeader("X-Forwarded-For", "7.7.7.7, 192.168.1.200"))
	wantStatus(t, w, http.StatusTooManyRequests)
}

func TestExchangeEmptyDeviceNameDefaultsToTv(t *testing.T) {
	e := newEnv(t)
	e.connect.claimErr = nil
	// Code van Yomi Connect: zonder naam.
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]string{"code": "BCDEFG"}), 200)
	if len(e.connect.claimed) != 1 {
		t.Fatal("onbekende lokale code moet naar Yomi Connect")
	}
	w := e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": "BCDEFG"})
	wantStatus(t, w, 200)
	// Lokale aanvraag zonder naam.
	w = e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{})
	code := decodeBody[map[string]string](t, w)["code"]
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]string{"code": code}), 200)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/exchange", map[string]string{"code": code}), 200)

	rows, err := e.db.Query(`SELECT name FROM devices ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		rows.Scan(&name)
		if name != "Tv" {
			t.Errorf("apparaatnaam = %q, wil Tv", name)
		}
		n++
	}
	if n != 2 {
		t.Fatalf("%d apparaten", n)
	}
}

func TestCapabilitiesAreNormalized(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	w := e.do(e.tv, "PUT", "/api/v1/capabilities", map[string]any{
		"video": []string{" H264 ", "AVC", "VP9"}, "audio": []string{"AAC", "E-AC-3", "aac"}, "hdr10": false, "maxWidth": 1920,
	}, withBearer(devTok))
	wantStatus(t, w, 200)
	var stored string
	e.db.QueryRow(`SELECT capabilities_json FROM devices`).Scan(&stored)
	if !strings.Contains(stored, `"video":["h264","vp9"]`) || !strings.Contains(stored, `"audio":["aac","eac3"]`) {
		t.Fatalf("opgeslagen = %s", stored)
	}
	// De opgeslagen capabilities gelden bij afspelen: HEVC kan deze tv niet.
	item, _ := e.film("Hevc", probeHEVC, "")
	w = e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, 200)
	if d := e.player.lastCall(t).d; d.Method != "video" {
		t.Fatalf("methode = %q, wil video", d.Method)
	}
}

func TestProgressAt90PercentMarksWatched(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	path := "/api/v1/progress/" + itoa(item)

	wantStatus(t, e.do(e.tv, "PUT", path, map[string]float64{"positionS": 1200, "durationS": 6000}, withBearer(sesTok)), http.StatusNoContent)
	home := func() []map[string]any {
		w := e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(sesTok))
		wantStatus(t, w, 200)
		return decodeBody[struct {
			V []map[string]any `json:"verderKijken"`
		}](t, w).V
	}
	if v := home(); len(v) != 1 {
		t.Fatalf("verderKijken na 20%% = %v", v)
	}
	wantStatus(t, e.do(e.tv, "PUT", path, map[string]float64{"positionS": 5450, "durationS": 6000}, withBearer(sesTok)), http.StatusNoContent)
	if v := home(); len(v) != 0 {
		t.Fatalf("gezien item staat nog in verderKijken: %v", v)
	}
	w := e.do(e.tv, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	d := decodeBody[struct {
		Progress struct {
			Watched bool `json:"watched"`
		} `json:"progress"`
	}](t, w)
	if !d.Progress.Watched {
		t.Fatalf("niet gezien: %s", w.Body)
	}
	w = e.do(e.tv, "PUT", path, map[string]float64{"positionS": 10, "durationS": 0}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantFout(t, w)
}

func TestCatalogRoutes(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	a, _ := e.film("Alpha", probeH264, "")
	e.film("Bravo", probeH264, "")
	w := e.do(e.tv, "GET", "/api/v1/items?kind=film&sort=titel&limit=1", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	l := decodeBody[struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	}](t, w)
	if l.Total != 2 || len(l.Items) != 1 || l.Items[0]["title"] != "Alpha" {
		t.Fatalf("overzicht = %s", w.Body)
	}
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/items?kind=boek", nil, withBearer(sesTok)), http.StatusBadRequest)
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/items/999", nil, withBearer(sesTok)), http.StatusNotFound)

	w = e.do(e.tv, "GET", "/api/v1/search?q=brav", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	if s := decodeBody[struct {
		Items []map[string]any `json:"items"`
	}](t, w); len(s.Items) != 1 || s.Items[0]["title"] != "Bravo" {
		t.Fatalf("zoeken = %s", w.Body)
	}

	wantStatus(t, e.do(e.tv, "PUT", "/api/v1/favorites/"+itoa(a), nil, withBearer(sesTok)), http.StatusNoContent)
	w = e.do(e.tv, "GET", "/api/v1/favorites", nil, withBearer(sesTok))
	if !strings.Contains(w.Body.String(), `"title":"Alpha"`) {
		t.Fatalf("favorieten = %s", w.Body)
	}
	wantStatus(t, e.do(e.tv, "DELETE", "/api/v1/favorites/"+itoa(a), nil, withBearer(sesTok)), http.StatusNoContent)
	w = e.do(e.tv, "GET", "/api/v1/favorites", nil, withBearer(sesTok))
	if strings.Contains(w.Body.String(), "Alpha") {
		t.Fatalf("favoriet niet verwijderd: %s", w.Body)
	}
}

func TestImagesHeaders(t *testing.T) {
	e := newEnv(t)
	jpg := strings.Repeat("a", 32)
	svg := strings.Repeat("b", 32)
	os.WriteFile(filepath.Join(e.images, jpg+".jpg"), []byte("\xff\xd8\xffjpeg"), 0o644)
	os.WriteFile(filepath.Join(e.images, svg+".svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0o644)

	for key, ct := range map[string]string{jpg: "image/jpeg", svg: "image/svg+xml"} {
		w := e.do(e.tv, "GET", "/api/v1/images/"+key+"?size=w780", nil)
		wantStatus(t, w, 200)
		h := w.Header()
		if h.Get("Content-Type") != ct || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != "sandbox" || h.Get("Cache-Control") != "max-age=86400" ||
			h.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: headers = %v", ct, h)
		}
	}
	w := e.do(e.tv, "GET", "/api/v1/images/"+strings.Repeat("c", 32), nil)
	wantStatus(t, w, http.StatusNotFound)
	wantFout(t, w)
}
