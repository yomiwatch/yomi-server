package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flowan/yomi-server/internal/db"
	"github.com/flowan/yomi-server/internal/scan"
	"github.com/flowan/yomi-server/internal/tmdb"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestRedactPath(t *testing.T) {
	cases := map[string]string{
		"/api/v1/stream/st_geheim/abc/index.m3u8":          "/api/v1/stream/[verborgen]",
		"/api/v1/subtitles/12/st_geheim.vtt?x=1":           "/api/v1/subtitles/[verborgen]",
		"/api/v1/items/3":                                  "/api/v1/items/3",
		"/admin/api/v1/status":                             "/admin/api/v1/status",
		"GET https://h/api/v1/stream/tok/s/seg1.m4s fout":  "GET https://h/api/v1/stream/[verborgen] fout",
		"twee /api/v1/stream/a/b en /api/v1/subtitles/c/d": "twee /api/v1/stream/[verborgen] en /api/v1/subtitles/[verborgen]",
	}
	for in, want := range cases {
		if got := redactPath(in); got != want {
			t.Errorf("redactPath(%q) = %q, wil %q", in, got, want)
		}
	}
}

func TestServerErrorLogRedacts(t *testing.T) {
	var buf bytes.Buffer
	l := serverErrorLog(slog.New(slog.NewJSONHandler(&buf, nil)), "tv")
	l.Printf("http: panic serving 1.2.3.4:5 GET /api/v1/stream/st_geheim/abc/x.m4s: boem")
	out := buf.String()
	if strings.Contains(out, "st_geheim") {
		t.Fatalf("token gelogd: %s", out)
	}
	if !strings.Contains(out, "boem") || !strings.Contains(out, `"server":"tv"`) {
		t.Fatalf("melding of servernaam ontbreekt: %s", out)
	}
}

func TestEffectiveCustomURL(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	// Niets ingesteld.
	if u, err := effectiveCustomURL(ctx, d, ""); u != "" || err != nil {
		t.Fatalf("leeg: %q, %v", u, err)
	}
	if _, err := d.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'https://tv.example.com')`); err != nil {
		t.Fatal(err)
	}
	// Instelling uit de database.
	if u, err := effectiveCustomURL(ctx, d, ""); u != "https://tv.example.com" || err != nil {
		t.Fatalf("instelling: %q, %v", u, err)
	}
	// Omgeving wint.
	if u, err := effectiveCustomURL(ctx, d, "https://env.example.org"); u != "https://env.example.org" || err != nil {
		t.Fatalf("omgeving: %q, %v", u, err)
	}
	// Ongeldige instelling: genegeerd met een fout.
	if _, err := d.Exec(`UPDATE settings SET value = 'http://onveilig.example.com' WHERE key = 'custom_url'`); err != nil {
		t.Fatal(err)
	}
	if u, err := effectiveCustomURL(ctx, d, ""); u != "" || err == nil {
		t.Fatalf("ongeldig: %q, %v (wil leeg en een fout)", u, err)
	}
	// Ook een naam onder de Yomi-zone is ongeldig.
	if _, err := d.Exec(`UPDATE settings SET value = 'https://abc.s.yomi.watch' WHERE key = 'custom_url'`); err != nil {
		t.Fatal(err)
	}
	if u, err := effectiveCustomURL(ctx, d, ""); u != "" || err == nil {
		t.Fatalf("zone: %q, %v (wil leeg en een fout)", u, err)
	}
}

func TestDockerBridgeWarning(t *testing.T) {
	noLAN := errors.New("geen privé IPv4-adres gevonden")
	cases := []struct {
		docker            bool
		advertise, custom string
		detected          string
		detectErr         error
		want              bool
	}{
		{true, "", "", "172.17.0.2", nil, true},
		{true, "", "", "172.31.255.1", nil, true},
		{true, "", "", "192.168.1.10", nil, false},
		{true, "", "", "172.32.0.1", nil, false},
		{true, "192.168.1.10", "", "172.17.0.2", nil, false},
		{true, "", "https://tv.example.com", "172.17.0.2", nil, false},
		{false, "", "", "172.17.0.2", nil, false},
		{true, "", "", "", nil, false},
		// Geen bruikbaar LAN-adres in Docker: ook waarschuwen.
		{true, "", "", "", noLAN, true},
		{true, "192.168.1.10", "", "", noLAN, false},
		{true, "", "https://tv.example.com", "", noLAN, false},
		{false, "", "", "", noLAN, false},
	}
	for _, c := range cases {
		if got := dockerBridgeWarning(c.docker, c.advertise, c.custom, c.detected, c.detectErr); got != c.want {
			t.Errorf("dockerBridgeWarning(%v, %q, %q, %q, %v) = %v, wil %v", c.docker, c.advertise, c.custom, c.detected, c.detectErr, got, c.want)
		}
	}
}

func TestServerErrorLogTLSHandshakeIsDebug(t *testing.T) {
	var buf bytes.Buffer
	h := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	l := serverErrorLog(slog.New(h), "tv")
	l.Printf("http: TLS handshake error from 192.168.1.20:5123: EOF")
	l.Printf("http: Accept error: te veel bestanden")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("regels = %d: %s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"level":"DEBUG"`) {
		t.Errorf("TLS-handshakefout niet op Debug: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"level":"WARN"`) {
		t.Errorf("andere melding niet op Warn: %s", lines[1])
	}
}

func TestTranscodeDirError(t *testing.T) {
	foreign := errors.New(`transcodemap /transcode bevat andere bestanden; kies een lege map`)
	if got := transcodeDirError(foreign).Error(); strings.Count(got, "transcodemap") != 1 || strings.Count(got, "kies een lege map") != 1 {
		t.Errorf("vreemde map: %q", got)
	}
	perm := fmt.Errorf("transcodemap markeren: %w", &fs.PathError{Op: "open", Path: "/transcode/.yomi-transcode", Err: fs.ErrPermission})
	got := transcodeDirError(perm).Error()
	if strings.Contains(got, "kies een lege map") || !strings.Contains(got, "PUID") || strings.Count(got, "transcodemap") != 1 {
		t.Errorf("geen rechten: %q", got)
	}
	if !errors.Is(transcodeDirError(perm), fs.ErrPermission) {
		t.Error("fs.ErrPermission niet meer herkenbaar")
	}
}

type fakeScanner struct {
	mu    sync.Mutex
	calls []int64
	fail  int64
}

func (f *fakeScanner) ScanLibrary(ctx context.Context, id int64) (scan.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	if id == f.fail {
		return scan.Result{}, errors.New("map onleesbaar")
	}
	return scan.Result{Added: 1}, nil
}

func (f *fakeScanner) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeMatcher struct {
	mu sync.Mutex
	n  int
}

func (f *fakeMatcher) EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return tmdb.EnrichResult{}, nil
}

func (f *fakeMatcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func addLibraries(t *testing.T, d *sql.DB) {
	t.Helper()
	for _, l := range []struct{ kind, path string }{{"films", "/media/Films"}, {"series", "/media/Series"}} {
		if _, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES(?, ?)`, l.kind, l.path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanAll(t *testing.T) {
	d := testDB(t)
	sc, m := &fakeScanner{fail: 1}, &fakeMatcher{}
	log := slog.New(slog.DiscardHandler)
	// Zonder bibliotheken: niets scannen en niet verrijken.
	scanAll(context.Background(), d, sc, m, log)
	if sc.n() != 0 || m.count() != 0 {
		t.Fatalf("zonder bibliotheken: %d scans, %d verrijkingen", sc.n(), m.count())
	}
	addLibraries(t, d)
	scanAll(context.Background(), d, sc, m, log)
	// Een mislukte scan (bibliotheek 1) houdt de volgende niet tegen.
	if len(sc.calls) != 2 || sc.calls[0] != 1 || sc.calls[1] != 2 {
		t.Fatalf("scans = %v, wil [1 2]", sc.calls)
	}
	if m.count() != 1 {
		t.Fatalf("verrijkingen = %d, wil 1", m.count())
	}
}

func TestScanAllStopsWhenCancelled(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc, m := &fakeScanner{}, &fakeMatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	scanAll(ctx, d, sc, m, slog.New(slog.DiscardHandler))
	if sc.n() != 0 || m.count() != 0 {
		t.Fatalf("na annuleren: %d scans, %d verrijkingen", sc.n(), m.count())
	}
}

func TestScanLoop(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc, m := &fakeScanner{}, &fakeMatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		scanLoop(ctx, d, sc, m, 20*time.Millisecond, slog.New(slog.DiscardHandler))
		close(done)
	}()
	// Meteen een ronde, daarna periodiek.
	deadline := time.Now().Add(5 * time.Second)
	for m.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("na 5 s pas %d rondes", m.count())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scanLoop stopt niet na annuleren")
	}
}

func TestHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/api/v1/setup" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer ok.Close()
	if err := healthcheck(ok.URL); err != nil {
		t.Fatalf("gezonde server: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	if err := healthcheck(bad.URL); err == nil {
		t.Fatal("status 500 geeft geen fout")
	}
	if err := healthcheck("http://127.0.0.1:1"); err == nil {
		t.Fatal("dichte poort geeft geen fout")
	}
}
