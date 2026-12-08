package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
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
		"/api/v1/stream/st_secret/abc/index.m3u8":          "/api/v1/stream/[redacted]",
		"/api/v1/subtitles/12/st_secret.vtt?x=1":           "/api/v1/subtitles/[redacted]",
		"/api/v1/items/3":                                  "/api/v1/items/3",
		"/admin/api/v1/status":                             "/admin/api/v1/status",
		"GET https://h/api/v1/stream/tok/s/seg1.m4s error": "GET https://h/api/v1/stream/[redacted] error",
		"two /api/v1/stream/a/b and /api/v1/subtitles/c/d": "two /api/v1/stream/[redacted] and /api/v1/subtitles/[redacted]",
	}
	for in, want := range cases {
		if got := redactPath(in); got != want {
			t.Errorf("redactPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServerErrorLogRedacts(t *testing.T) {
	var buf bytes.Buffer
	l := serverErrorLog(slog.New(slog.NewJSONHandler(&buf, nil)), "tv")
	l.Printf("http: panic serving 1.2.3.4:5 GET /api/v1/stream/st_secret/abc/x.m4s: boom")
	out := buf.String()
	if strings.Contains(out, "st_secret") {
		t.Fatalf("token logged: %s", out)
	}
	if !strings.Contains(out, "boom") || !strings.Contains(out, `"server":"tv"`) {
		t.Fatalf("message or server name missing: %s", out)
	}
}

func TestEffectiveCustomURL(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	// Nothing set.
	if u, src, err := effectiveCustomURL(ctx, d, ""); u != "" || src != "" || err != nil {
		t.Fatalf("empty: %q, %q, %v", u, src, err)
	}
	if _, err := d.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'https://tv.example.com')`); err != nil {
		t.Fatal(err)
	}
	// Setting from the database.
	if u, src, err := effectiveCustomURL(ctx, d, ""); u != "https://tv.example.com" || src != "setting" || err != nil {
		t.Fatalf("setting: %q, %q, %v", u, src, err)
	}
	// Environment wins.
	if u, src, err := effectiveCustomURL(ctx, d, "https://env.example.org"); u != "https://env.example.org" || src != "env" || err != nil {
		t.Fatalf("environment: %q, %q, %v", u, src, err)
	}
	// Invalid setting: ignored with an error.
	if _, err := d.Exec(`UPDATE settings SET value = 'http://insecure.example.com' WHERE key = 'custom_url'`); err != nil {
		t.Fatal(err)
	}
	u, src, err := effectiveCustomURL(ctx, d, "")
	if u != "" || src != "" || err == nil {
		t.Fatalf("invalid: %q, %q, %v (want empty and an error)", u, src, err)
	}
	// The error names the rejected value, for GET /settings.
	var inv *invalidCustomURLError
	if !errors.As(err, &inv) || inv.URL != "http://insecure.example.com" {
		t.Fatalf("invalid: error %v is not an invalidCustomURLError for the stored value", err)
	}
	// A name under the Yomi zone is invalid too.
	if _, err := d.Exec(`UPDATE settings SET value = 'https://abc.yomi.direct' WHERE key = 'custom_url'`); err != nil {
		t.Fatal(err)
	}
	if u, src, err := effectiveCustomURL(ctx, d, ""); u != "" || src != "" || err == nil {
		t.Fatalf("zone: %q, %q, %v (want empty and an error)", u, src, err)
	}
}

func TestDockerBridgeWarning(t *testing.T) {
	noLAN := errors.New("no private IPv4 address found")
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
		// No usable LAN address in Docker: warn too.
		{true, "", "", "", noLAN, true},
		{true, "192.168.1.10", "", "", noLAN, false},
		{true, "", "https://tv.example.com", "", noLAN, false},
		{false, "", "", "", noLAN, false},
	}
	for _, c := range cases {
		if got := dockerBridgeWarning(c.docker, c.advertise, c.custom, c.detected, c.detectErr); got != c.want {
			t.Errorf("dockerBridgeWarning(%v, %q, %q, %q, %v) = %v, want %v", c.docker, c.advertise, c.custom, c.detected, c.detectErr, got, c.want)
		}
	}
}

func TestServerErrorLogTLSHandshakeIsDebug(t *testing.T) {
	var buf bytes.Buffer
	h := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	l := serverErrorLog(slog.New(h), "tv")
	l.Printf("http: TLS handshake error from 192.168.1.20:5123: EOF")
	l.Printf("http: Accept error: too many open files")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d: %s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"level":"DEBUG"`) {
		t.Errorf("TLS handshake error not at Debug: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"level":"WARN"`) {
		t.Errorf("other message not at Warn: %s", lines[1])
	}
}

func TestTranscodeDirError(t *testing.T) {
	foreign := errors.New(`transcode folder /transcode contains other files; choose an empty folder`)
	if got := transcodeDirError(foreign).Error(); strings.Count(got, "transcode folder") != 1 || strings.Count(got, "choose an empty folder") != 1 {
		t.Errorf("foreign folder: %q", got)
	}
	perm := fmt.Errorf("mark transcode folder: %w", &fs.PathError{Op: "open", Path: "/transcode/.yomi-transcode", Err: fs.ErrPermission})
	got := transcodeDirError(perm).Error()
	if strings.Contains(got, "choose an empty folder") || !strings.Contains(got, "PUID") || strings.Count(got, "transcode folder") != 1 {
		t.Errorf("no permission: %q", got)
	}
	if !errors.Is(transcodeDirError(perm), fs.ErrPermission) {
		t.Error("fs.ErrPermission no longer recognisable")
	}
}

type fakeScanner struct {
	mu     sync.Mutex
	calls  []int64
	fail   int64
	err    error          // the error for library fail (default "folder unreadable")
	before func()         // runs at the start of every scan
	onScan func(id int64) // runs during a successful scan
}

func (f *fakeScanner) ScanTitle(ctx context.Context, id int64) (scan.Result, error) {
	return scan.Result{}, nil
}

func (f *fakeScanner) SetEpisodeNumber(ctx context.Context, id int64, season, episode int) (int64, int64, error) {
	return 0, id, nil
}

func (f *fakeScanner) ClearEpisodeNumber(ctx context.Context, id int64) (int64, int64, error) {
	return 0, id, nil
}

func (f *fakeScanner) ScanLibrary(ctx context.Context, id int64) (scan.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	if f.before != nil {
		f.before()
	}
	if id == f.fail {
		if f.err != nil {
			return scan.Result{}, f.err
		}
		return scan.Result{}, errors.New("folder unreadable")
	}
	if f.onScan != nil {
		f.onScan(id)
	}
	return scan.Result{Added: 1}, nil
}

func (f *fakeScanner) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeMatcher struct {
	mu            sync.Mutex
	n             int
	backfilled    int
	backfillLimit int
	onEnrich      func()
}

func (f *fakeMatcher) BackfillRatings(ctx context.Context, limit int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backfilled++
	f.backfillLimit = limit
	return 0, nil
}

func (f *fakeMatcher) EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	if f.onEnrich != nil {
		f.onEnrich()
	}
	return tmdb.EnrichResult{}, nil
}

func (f *fakeMatcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func addLibraries(t *testing.T, d *sql.DB) {
	t.Helper()
	for _, l := range []struct{ kind, path string }{{"movies", "/media/Movies"}, {"series", "/media/Series"}} {
		if _, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES(?, ?)`, l.kind, l.path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanAll(t *testing.T) {
	d := testDB(t)
	sc, m := &fakeScanner{fail: 1}, &fakeMatcher{}
	log := slog.New(slog.DiscardHandler)
	// Without libraries: scan nothing and do not enrich.
	scanAll(context.Background(), d, sc, m, nil, log)
	if sc.n() != 0 || m.count() != 0 {
		t.Fatalf("without libraries: %d scans, %d enrichments", sc.n(), m.count())
	}
	addLibraries(t, d)
	ev := events.New(d, time.Now)
	scanAll(context.Background(), d, sc, m, ev, log)
	// A failed scan (library 1) does not hold back the next one.
	if len(sc.calls) != 2 || sc.calls[0] != 1 || sc.calls[1] != 2 {
		t.Fatalf("scans = %v, want [1 2]", sc.calls)
	}
	if m.count() != 1 {
		t.Fatalf("enrichments = %d, want 1", m.count())
	}
	// The outcome of each scan is in the event log, newest first.
	list, err := ev.List(context.Background(), 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("events = %+v, err %v", list, err)
	}
	if list[1].Kind != "scan_failed" || *list[1].LibraryID != 1 || list[0].Kind != "items_added" ||
		*list[0].LibraryID != 2 || list[0].Data["count"] != float64(1) {
		t.Fatalf("events = %+v, want scan_failed (1) then items_added (2)", list)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.backfilled != 1 {
		t.Fatalf("rating backfills = %d, want 1 after the enrichment", m.backfilled)
	}
	if m.backfillLimit != tmdb.BackfillLimit {
		t.Fatalf("backfill limit %d, want %d", m.backfillLimit, tmdb.BackfillLimit)
	}
}

// The loop writes unrecognized events after the TMDB enrichment, so a
// title TMDB could not match is included (reason no_match).
func TestScanAllUnrecognizedAfterEnrichment(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc := &fakeScanner{onScan: func(id int64) {
		if id != 1 {
			return
		}
		r, err := d.Exec(`INSERT INTO items(kind, library_id, title, sort_title, status, added_at)
			VALUES('movie', 1, 'film', 'film', 'ok', ?)`, time.Now().Unix())
		if err != nil {
			t.Error(err)
			return
		}
		item, _ := r.LastInsertId()
		d.Exec(`INSERT INTO files(item_id, path) VALUES(?, '/media/Movies/film_2019_final.mkv')`, item)
	}}
	m := &fakeMatcher{onEnrich: func() {
		d.Exec(`UPDATE items SET status = 'unrecognized' WHERE title = 'film'`)
	}}
	ev := events.New(d, time.Now)
	scanAll(context.Background(), d, sc, m, ev, slog.New(slog.DiscardHandler))
	list, err := ev.List(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var unrec []events.Event
	for _, e := range list {
		if e.Kind == "unrecognized" {
			unrec = append(unrec, e)
		}
	}
	if len(unrec) != 1 || unrec[0].Data["reason"] != "no_match" || unrec[0].Data["path"] != "/media/Movies/film_2019_final.mkv" {
		t.Fatalf("unrecognized events = %+v, want one no_match", unrec)
	}
}

// A library already being scanned from the admin API, or a scan stopped
// there, is no failure: no scan_failed event, and the other libraries and
// the enrichment still run.
func TestScanAllSkipsRunningAndStopped(t *testing.T) {
	for _, err := range []error{httpapi.ErrScanRunning, fmt.Errorf("read library: %w", context.Canceled)} {
		d := testDB(t)
		addLibraries(t, d)
		sc, m := &fakeScanner{fail: 1, err: err}, &fakeMatcher{}
		ev := events.New(d, time.Now)
		scanAll(context.Background(), d, sc, m, ev, slog.New(slog.DiscardHandler))
		list, lerr := ev.List(context.Background(), 10)
		if lerr != nil || len(list) != 1 || list[0].Kind != "items_added" || *list[0].LibraryID != 2 {
			t.Fatalf("%v: events = %+v, err %v", err, list, lerr)
		}
		if sc.n() != 2 || m.count() != 1 {
			t.Fatalf("%v: %d scans, %d enrichments", err, sc.n(), m.count())
		}
	}
}

// The server stopping during a scan ends the round: no further scans, no
// enrichment and no events.
func TestScanAllShutdownDuringScan(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc, m := &fakeScanner{fail: 1, err: context.Canceled, onScan: func(int64) {}}, &fakeMatcher{}
	sc.before = cancel
	ev := events.New(d, time.Now)
	var logs bytes.Buffer
	scanAll(ctx, d, sc, m, ev, slog.New(slog.NewTextHandler(&logs, nil)))
	list, err := ev.List(context.Background(), 10)
	if err != nil || len(list) != 0 || sc.n() != 1 || m.count() != 0 {
		t.Fatalf("events %+v (%v), %d scans, %d enrichments", list, err, sc.n(), m.count())
	}
	if strings.Contains(logs.String(), "scan failed") || strings.Contains(logs.String(), "scan stopped") {
		t.Fatalf("a shutdown is logged as a scan outcome: %s", logs.String())
	}
}

func TestScanAllStopsWhenCancelled(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc, m := &fakeScanner{}, &fakeMatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	scanAll(ctx, d, sc, m, nil, slog.New(slog.DiscardHandler))
	if sc.n() != 0 || m.count() != 0 {
		t.Fatalf("after cancelling: %d scans, %d enrichments", sc.n(), m.count())
	}
}

func TestScanLoop(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc, m := &fakeScanner{}, &fakeMatcher{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		scanLoop(ctx, d, sc, m, nil, 20*time.Millisecond, slog.New(slog.DiscardHandler))
		close(done)
	}()
	// One round right away, then periodically.
	deadline := time.Now().Add(5 * time.Second)
	for m.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("only %d rounds after 5 s", m.count())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scanLoop does not stop after cancelling")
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
		t.Fatalf("healthy server: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	if err := healthcheck(bad.URL); err == nil {
		t.Fatal("status 500 gives no error")
	}
	if err := healthcheck("http://127.0.0.1:1"); err == nil {
		t.Fatal("closed port gives no error")
	}
}

func TestServeErrorPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	listenErr := (&http.Server{Addr: ":" + strconv.Itoa(port)}).ListenAndServe()

	want := "port " + strconv.Itoa(port) + " is already in use by another program (Jellyfin or Emby use 8096; another Yomi?) — set YOMI_PORT to a free port"
	got := serveError(port, listenErr)
	if got.Error() != want {
		t.Errorf("got %q, want %q", got, want)
	}
	var pe *portInUseError
	if !errors.As(got, &pe) || pe.Port != port {
		t.Errorf("want portInUseError with port %d, got %#v", port, pe)
	}
	other := errors.New("boom")
	if got := serveError(1, other); !errors.Is(got, other) || strings.Contains(got.Error(), "in use") {
		t.Errorf("other errors stay as they are, got %v", got)
	}
}

type resumingScanner struct {
	*fakeScanner
	resumed int
}

func (r *resumingScanner) ResumeRefetches() { r.resumed++ }

// After the loop's enrichment unfinished re-fetches (of ratings and texts)
// resume.
func TestScanAllResumesRefetches(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	sc := &resumingScanner{fakeScanner: &fakeScanner{}}
	scanAll(context.Background(), d, sc, &fakeMatcher{}, nil, slog.New(slog.DiscardHandler))
	if sc.resumed != 1 {
		t.Fatalf("resumed %d times, want 1", sc.resumed)
	}
}

// mergingScanner is a fakeScanner that merges versions through a real
// httpapi.API, as the server's scan loop does.
type mergingScanner struct {
	*fakeScanner
	api *httpapi.API
}

func (m mergingScanner) MergeVersions(ctx context.Context, item int64) map[int64]int64 {
	return m.api.MergeVersions(ctx, item)
}

// Movies with the same TMDB match are merged after the enrichment, with an event.
func TestScanAllMergesVersions(t *testing.T) {
	d := testDB(t)
	addLibraries(t, d)
	for i, p := range []string{"/media/Movies/Film (2001) 1080p.mkv", "/media/Movies/Film (2001) 2160p.mkv"} {
		r, err := d.Exec(`INSERT INTO items(kind, library_id, title, sort_title, tmdb_id, status, added_at)
			VALUES('movie', 1, 'Film', 'film', 7, 'ok', ?)`, i+1)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		if _, err := d.Exec(`INSERT INTO files(item_id, path) VALUES(?, ?)`, id, p); err != nil {
			t.Fatal(err)
		}
	}
	ev := events.New(d, time.Now)
	sc := mergingScanner{&fakeScanner{}, httpapi.New(httpapi.Config{DB: d, Events: ev, Logger: slog.New(slog.DiscardHandler)})}
	scanAll(context.Background(), d, sc, &fakeMatcher{}, ev, slog.New(slog.DiscardHandler))
	list, _ := ev.List(context.Background(), 10)
	var got []events.Event
	for _, e := range list {
		if e.Kind == "versions_merged" {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0].Data["title"] != "Film" || got[0].Data["versions"] != float64(2) || got[0].LibraryID == nil || *got[0].LibraryID != 1 {
		t.Fatalf("events = %+v", list)
	}
}
