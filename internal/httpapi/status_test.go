package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

type statusResp struct {
	OK       bool     `json:"ok"`
	Problems []string `json:"problems"`
	Counts   struct {
		Movies   int `json:"movies"`
		Series   int `json:"series"`
		Episodes int `json:"episodes"`
	} `json:"counts"`
	Watching []struct {
		DeviceID    int64  `json:"deviceId"`
		DeviceName  string `json:"deviceName"`
		ProfileName string `json:"profileName"`
		ItemID      int64  `json:"itemId"`
		Title       string `json:"title"`
		Method      string `json:"method"`
	} `json:"watching"`
	Hardware struct {
		Kind    string   `json:"kind"`
		H264    bool     `json:"h264"`
		HEVC    bool     `json:"hevc"`
		Speed4K *float64 `json:"speed4K"`
		Mode    string   `json:"mode"`
	} `json:"hardware"`
	Connect *struct {
		Registered           bool       `json:"registered"`
		Address              string     `json:"address"`
		Hostname             string     `json:"hostname"`
		CertificateExpiresAt *time.Time `json:"certificateExpiresAt"`
		LastError            string     `json:"lastError"`
		LastErrorDetail      *string    `json:"lastErrorDetail"`
		ClockOffsetSeconds   *int64     `json:"clockOffsetSeconds"`
	} `json:"connect"`
	Scans      []statusScan `json:"scans"`
	Enrichment struct {
		Running bool `json:"running"`
		Done    int  `json:"done"`
		Total   int  `json:"total"`
	} `json:"enrichment"`
}

func (e *env) status() statusResp {
	e.t.Helper()
	w := e.adminDo("GET", "/status", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[statusResp](e.t, w)
}

func TestStatusOKWhenAllFine(t *testing.T) {
	e := newEnv(t)
	e.movie("Alpha", probeH264, "")
	e.movie("Broken", probeH264, "unreadable") // not playable: not counted
	e.series("Show")
	s := e.status()
	if !s.OK || len(s.Problems) != 0 {
		t.Fatalf("ok %v problems %v", s.OK, s.Problems)
	}
	if s.Counts.Movies != 1 || s.Counts.Series != 1 || s.Counts.Episodes != 1 {
		t.Fatalf("counts %+v", s.Counts)
	}
	if s.Hardware.Kind != "cpu" || !s.Hardware.H264 || s.Hardware.Mode != "auto" || s.Hardware.Speed4K == nil {
		t.Fatalf("hardware %+v", s.Hardware)
	}
	if s.Connect == nil || !s.Connect.Registered || s.Connect.Address != "192.168.1.10:8443" ||
		s.Connect.Hostname != "abc.yomi.direct" || s.Connect.CertificateExpiresAt == nil ||
		s.Connect.LastError != "" || s.Connect.LastErrorDetail != nil {
		t.Fatalf("connect %+v", s.Connect)
	}
	if s.Watching == nil || s.Scans == nil || len(s.Watching) != 0 {
		t.Fatalf("watching %v scans %v: want empty lists", s.Watching, s.Scans)
	}
	e.adminDo("PUT", "/settings", map[string]any{"hardwareMode": "cpu"})
	if m := e.status().Hardware.Mode; m != "cpu" {
		t.Fatalf("mode %q", m)
	}

	// Field names are case-sensitive for the admin UI (encoding/json is not).
	if w := e.adminDo("GET", "/status", nil); !strings.Contains(w.Body.String(), `"speed4K":`) ||
		!strings.Contains(w.Body.String(), `"lastErrorDetail":null`) {
		t.Fatalf("status = %s", w.Body)
	}

	// Counts are cached for 5 s; after that a status answers with the
	// cached counts at once and counts again in the background.
	e.movie("Beta", probeH264, "")
	if n := e.status().Counts.Movies; n != 1 {
		t.Fatalf("movies within 5 s = %d, want the cached 1", n)
	}
	e.clock.add(6 * time.Second)
	e.status()
	e.api.Wait()
	if n := e.status().Counts.Movies; n != 2 {
		t.Fatalf("movies after 6 s and a refresh = %d, want 2", n)
	}
}

func TestStatusConnectError(t *testing.T) {
	e := newEnv(t)
	e.connect.status.LastError, e.connect.status.LastErrorDetail = connect.ErrCodeConfig, "internal_error"
	s := e.status()
	if s.Connect.LastError != "config_failed" || s.Connect.LastErrorDetail == nil || *s.Connect.LastErrorDetail != "internal_error" {
		t.Fatalf("connect %+v", s.Connect)
	}
}

func TestStatusConnectClock(t *testing.T) {
	e := newEnv(t)
	if s := e.status(); s.Connect.ClockOffsetSeconds != nil {
		t.Fatalf("clock offset without a clock error: %d", *s.Connect.ClockOffsetSeconds)
	}
	e.connect.status.LastError, e.connect.status.LastErrorDetail = connect.ErrCodeClock, "invalid_signature"
	e.connect.status.ClockOffset = -(7*time.Minute + 400*time.Millisecond)
	s := e.status()
	if s.Connect.LastError != "clock_wrong" || s.Connect.ClockOffsetSeconds == nil || *s.Connect.ClockOffsetSeconds != -420 {
		t.Fatalf("connect %+v", s.Connect)
	}
}

func TestStatusProblems(t *testing.T) {
	t.Run("no libraries and no key", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.BuiltinTMDBKey = "" })
		e.db.Exec(`DELETE FROM libraries`)
		s := e.status()
		if s.OK || !slices.Contains(s.Problems, "no_libraries") || !slices.Contains(s.Problems, "no_tmdb_key") || len(s.Problems) != 2 {
			t.Fatalf("ok %v problems %v", s.OK, s.Problems)
		}
	})
	for _, c := range []struct {
		name string
		st   func(now time.Time) connect.ConnectStatus
		want []string
	}{
		{"not registered", func(time.Time) connect.ConnectStatus { return connect.ConnectStatus{} },
			[]string{"connect_not_registered"}},
		{"no certificate", func(time.Time) connect.ConnectStatus { return connect.ConnectStatus{Registered: true} },
			[]string{"certificate_missing"}},
		{"expiring", func(now time.Time) connect.ConnectStatus {
			exp := now.Add(13 * 24 * time.Hour)
			return connect.ConnectStatus{Registered: true, CertificateExpiresAt: &exp}
		}, []string{"certificate_expiring"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.connect.status = c.st(e.clock.now())
			s := e.status()
			if s.OK || !slices.Equal(s.Problems, c.want) {
				t.Fatalf("ok %v problems %v, want %v", s.OK, s.Problems, c.want)
			}
		})
	}
	t.Run("custom URL: no certificate problems", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.CustomURL = "https://tv.example.com" })
		e.connect.status = connect.ConnectStatus{Registered: true, Address: "https://tv.example.com"}
		if s := e.status(); !s.OK {
			t.Fatalf("problems %v", s.Problems)
		}
	})
	t.Run("custom URL: not registered is no problem", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.CustomURL, c.CustomURLSource = "https://tv.example.com", "env" })
		e.connect.status = connect.ConnectStatus{LastError: connect.ErrCodeRegister}
		s := e.status()
		if !s.OK || len(s.Problems) != 0 {
			t.Fatalf("ok %v problems %v", s.OK, s.Problems)
		}
		// The connect state itself is still reported.
		if s.Connect == nil || s.Connect.Registered || s.Connect.LastError != "register_failed" {
			t.Fatalf("connect %+v", s.Connect)
		}
	})
	t.Run("transcode folder full", func(t *testing.T) {
		e := newEnv(t)
		e.player.diskFull = true
		e.status() // starts the check in the background
		e.api.Wait()
		if s := e.status(); s.OK || !slices.Equal(s.Problems, []string{"transcode_dir_full"}) {
			t.Fatalf("problems %v", s.Problems)
		}
	})
	t.Run("no connect", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.Connect = nil })
		if s := e.status(); !s.OK || s.Connect != nil {
			t.Fatalf("problems %v connect %+v", s.Problems, s.Connect)
		}
	})
}

func TestStatusWatching(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	s := e.status()
	if len(s.Watching) != 1 {
		t.Fatalf("watching %+v", s.Watching)
	}
	got := s.Watching[0]
	if got.DeviceID == 0 || got.DeviceName != "Living room" || got.ProfileName != "Anna" ||
		got.ItemID != item || got.Title != "Alpha" || got.Method != "remux" {
		t.Fatalf("watching %+v", got)
	}
}

// A session the player has reaped (the TV stopped fetching) disappears
// from "watching", and its record is forgotten; building the status does
// not mark sessions as used.
func TestStatusWatchingDropsReapedSessions(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	e.player.mu.Lock()
	var sid string
	for id := range e.player.sessions {
		sid = id
	}
	gets := len(e.player.gets)
	e.player.mu.Unlock()
	if s := e.status(); len(s.Watching) != 1 {
		t.Fatalf("watching %+v", s.Watching)
	}
	e.player.mu.Lock()
	touched := len(e.player.gets) != gets
	delete(e.player.sessions, sid) // reaped by the player, no DELETE from the TV
	e.player.mu.Unlock()
	if touched {
		t.Fatal("GET /status marked the session as used")
	}
	if s := e.status(); len(s.Watching) != 0 {
		t.Fatalf("reaped session still watching: %+v", s.Watching)
	}
	e.api.mu.Lock()
	_, still := e.api.plays[sid]
	e.api.mu.Unlock()
	if still {
		t.Fatal("record of the reaped session not forgotten")
	}
}

// A session that is idle beyond its timeout but not reaped yet is dropped
// too, and stopped: without its record the TV could not use it anyway.
func TestStatusWatchingStopsIdleSessions(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	e.player.mu.Lock()
	var sid string
	for id := range e.player.sessions {
		sid = id
	}
	e.player.idle = map[string]bool{sid: true}
	e.player.mu.Unlock()
	if s := e.status(); len(s.Watching) != 0 {
		t.Fatalf("idle session still watching: %+v", s.Watching)
	}
	e.api.Wait() // stopping happens in the background
	e.player.mu.Lock()
	stopped := slices.Contains(e.player.stopped, sid)
	e.player.mu.Unlock()
	if !stopped {
		t.Fatal("idle session not stopped")
	}
}

type statusScan struct {
	LibraryID int64  `json:"libraryId"`
	Phase     string `json:"phase"`
	Done      int    `json:"done"`
	Total     *int   `json:"total"`
}

func (s statusScan) String() string {
	total := "null"
	if s.Total != nil {
		total = strconv.Itoa(*s.Total)
	}
	return fmt.Sprintf("%d:%s:%d/%s", s.LibraryID, s.Phase, s.Done, total)
}

func (e *env) scanStates() string {
	e.t.Helper()
	w := e.adminDo("GET", "/status", nil)
	if !strings.Contains(w.Body.String(), `"scans":[`) {
		e.t.Fatalf("status = %s", w.Body)
	}
	return fmt.Sprint(decodeBody[statusResp](e.t, w).Scans)
}

// Every started scan is in /status.scans with its phase: queued while it
// waits, walking and probing from the scanner, matching during the TMDB
// enrichment after an admin scan.
func TestStatusScanPhases(t *testing.T) {
	e := newEnv(t)
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('series', ?)`, filepath.Join(e.media, "series"))
	if err != nil {
		t.Fatal(err)
	}
	lib2, _ := res.LastInsertId()
	if got := e.scanStates(); got != "[]" {
		t.Fatalf("idle: %s", got)
	}

	step := make(chan struct{})
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		if id != e.lib {
			return scan.Result{}, nil
		}
		e.scanner.setProgress(id, &scan.Progress{Phase: scan.PhaseWalking, Done: 7})
		<-step
		e.scanner.setProgress(id, &scan.Progress{Phase: scan.PhaseProbing, Done: 3, Total: 9})
		<-step
		e.scanner.setProgress(id, nil)
		return scan.Result{}, nil
	}
	enriching := make(chan struct{})
	e.matcher.enrichHook = func(ctx context.Context) {
		e.matcher.setProgress(2, 5, true)
		<-enriching
		e.matcher.setProgress(5, 5, false)
	}
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	l1 := itoa(e.lib)
	eventually(t, "walking", func() bool { return e.scanStates() == "["+l1+":walking:7/null]" })

	// A scan the scanner reports as queued (waiting for the first one).
	e.scanner.setProgress(lib2, &scan.Progress{Phase: scan.PhaseQueued})
	if got, want := e.scanStates(), "["+l1+":walking:7/null "+itoa(lib2)+":queued:0/null]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	e.scanner.setProgress(lib2, nil)

	step <- struct{}{}
	eventually(t, "probing", func() bool { return e.scanStates() == "["+l1+":probing:3/9]" })
	step <- struct{}{}
	eventually(t, "matching", func() bool { return e.scanStates() == "["+l1+":matching:2/5]" })
	close(enriching)
	e.api.Wait()
	if got := e.scanStates(); got != "[]" {
		t.Fatalf("after the scan: %s", got)
	}
}

// A scan that is registered but has not reached the scanner yet is queued;
// during matching without enrichment progress the total is unknown.
func TestStatusScanQueuedAndMatchingWithoutTotal(t *testing.T) {
	e := newEnv(t)
	gate := make(chan struct{})
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		<-gate
		return scan.Result{}, nil
	}
	backfill := make(chan struct{})
	e.matcher.enrichHook = func(ctx context.Context) { <-backfill }
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	l1 := itoa(e.lib)
	if got := e.scanStates(); got != "["+l1+":queued:0/null]" {
		t.Fatalf("got %s", got)
	}
	close(gate)
	eventually(t, "matching", func() bool { return e.scanStates() == "["+l1+":matching:0/null]" })
	close(backfill)
	e.api.Wait()
}

func TestStatusEnrichment(t *testing.T) {
	e := newEnv(t)
	if w := e.adminDo("GET", "/status", nil); !strings.Contains(w.Body.String(), `"ratingRefetch":{"running":false,"done":0,"total":0}`) {
		t.Fatalf("status = %s", w.Body)
	}
	if s := e.status(); s.Enrichment.Running || s.Enrichment.Total != 0 {
		t.Fatalf("enrichment %+v", s.Enrichment)
	}
	e.matcher.setProgress(3, 10, true)
	s := e.status()
	if !s.Enrichment.Running || s.Enrichment.Done != 3 || s.Enrichment.Total != 10 {
		t.Fatalf("enrichment %+v", s.Enrichment)
	}
}

type libraryResp struct {
	ID             int64          `json:"id"`
	Progress       *float64       `json:"progress"`
	ItemCount      int            `json:"itemCount"`
	LastScanAt     *time.Time     `json:"lastScanAt"`
	LastScanResult map[string]any `json:"lastScanResult"`
	Scanning       bool           `json:"scanning"`
}

func (e *env) library(id int64) libraryResp {
	e.t.Helper()
	w := e.adminDo("GET", "/libraries", nil)
	wantStatus(e.t, w, http.StatusOK)
	for _, l := range decodeBody[[]libraryResp](e.t, w) {
		if l.ID == id {
			return l
		}
	}
	e.t.Fatalf("library %d not listed: %s", id, w.Body)
	return libraryResp{}
}

func TestLibraryLastScan(t *testing.T) {
	e := newEnv(t)
	if l := e.library(e.lib); l.LastScanAt != nil || l.LastScanResult != nil {
		t.Fatalf("before a scan: %+v", l)
	}
	w := e.adminDo("GET", "/libraries", nil)
	for _, f := range []string{`"progress":null`, `"lastScanAt":null`, `"lastScanResult":null`} {
		if !strings.Contains(w.Body.String(), f) {
			t.Fatalf("libraries lack %s: %s", f, w.Body)
		}
	}
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		return scan.Result{Added: 2, Updated: 1, Removed: 3, Problems: 1}, nil
	}
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	e.api.Wait()
	l := e.library(e.lib)
	if l.LastScanAt == nil || !l.LastScanAt.Equal(e.clock.now()) {
		t.Fatalf("lastScanAt %v", l.LastScanAt)
	}
	want := map[string]any{"added": 2.0, "updated": 1.0, "removed": 3.0, "problems": 1.0}
	if len(l.LastScanResult) != 4 || l.LastScanResult["added"] != want["added"] || l.LastScanResult["updated"] != want["updated"] ||
		l.LastScanResult["removed"] != want["removed"] || l.LastScanResult["problems"] != want["problems"] {
		t.Fatalf("lastScanResult %v", l.LastScanResult)
	}

	// The scan loop goes through API.ScanLibrary and records too; a failure
	// gives only a code, never the error text.
	e.clock.add(time.Hour)
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		return scan.Result{}, errors.New("library folder /media/x is empty")
	}
	if _, err := e.api.ScanLibrary(context.Background(), e.lib); err == nil {
		t.Fatal("expected the scan error")
	}
	l = e.library(e.lib)
	if !l.LastScanAt.Equal(e.clock.now()) || len(l.LastScanResult) != 1 || l.LastScanResult["error"] != "scan_failed" {
		t.Fatalf("after failure: %v %v", l.LastScanAt, l.LastScanResult)
	}
}

func TestScanStop(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{})
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		close(started)
		<-ctx.Done()
		return scan.Result{Added: 1}, ctx.Err()
	}
	stop := "/libraries/" + itoa(e.lib) + "/scan/stop"
	w := e.adminDo("POST", stop, map[string]string{})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "scan_not_running")

	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	<-started
	if !e.library(e.lib).Scanning {
		t.Fatal("not scanning")
	}
	// The loop does not scan a library that is already being scanned.
	if _, err := e.api.ScanLibrary(context.Background(), e.lib); !errors.Is(err, ErrScanRunning) {
		t.Fatalf("loop scan during an admin scan: %v", err)
	}
	wantStatus(t, e.adminDo("POST", stop, map[string]string{}), http.StatusNoContent)
	e.api.Wait()
	l := e.library(e.lib)
	if l.Scanning || l.LastScanResult["error"] != "scan_stopped" {
		t.Fatalf("after stop: %+v", l)
	}
	if e.matcher.enriched != 0 {
		t.Fatal("enrichment ran after a stopped scan")
	}
	w = e.adminDo("POST", stop, map[string]string{})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "scan_not_running")
	wantStatus(t, e.adminDo("POST", "/libraries/999/scan/stop", map[string]string{}), http.StatusNotFound)

	// A loop scan can be stopped too.
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		<-ctx.Done()
		return scan.Result{}, ctx.Err()
	}
	done := make(chan error)
	go func() {
		_, err := e.api.ScanLibrary(context.Background(), e.lib)
		done <- err
	}()
	eventually(t, "loop scan registered", func() bool { return e.library(e.lib).Scanning })
	wantStatus(t, e.adminDo("POST", stop, map[string]string{}), http.StatusNoContent)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("loop scan err %v", err)
	}
	if r := e.library(e.lib).LastScanResult; r["error"] != "scan_stopped" {
		t.Fatalf("loop scan result %v", r)
	}
}

// Stopping a scan when the server stops is no "stopped by the user": the
// last scan stays as it was, for admin and loop scans.
func TestScanCancelledByShutdownNotRecorded(t *testing.T) {
	srvCtx, stopServer := context.WithCancel(context.Background())
	e := newEnv(t, func(c *Config) { c.Context = srvCtx })
	started := make(chan struct{}, 2)
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		started <- struct{}{}
		<-ctx.Done()
		return scan.Result{}, ctx.Err()
	}
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	<-started
	stopServer()
	e.api.Wait()
	if l := e.library(e.lib); l.LastScanAt != nil || l.LastScanResult != nil || l.Scanning {
		t.Fatalf("admin scan cut off by shutdown: %+v", l)
	}

	loopCtx, stopLoop := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		_, err := e.api.ScanLibrary(loopCtx, e.lib)
		done <- err
	}()
	<-started
	stopLoop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("loop scan err %v", err)
	}
	if l := e.library(e.lib); l.LastScanAt != nil || l.LastScanResult != nil {
		t.Fatalf("loop scan cut off by shutdown: %+v", l)
	}
}

// A stop after the folder walk only stops the TMDB matching: 204, and the
// scan's own result stays.
func TestScanStopDuringMatching(t *testing.T) {
	e := newEnv(t)
	matching := make(chan struct{})
	e.matcher.enrichHook = func(ctx context.Context) {
		close(matching)
		<-ctx.Done()
	}
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	<-matching
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan/stop", map[string]string{}), http.StatusNoContent)
	e.api.Wait()
	l := e.library(e.lib)
	if l.Scanning || l.LastScanResult["added"] != 1.0 || l.LastScanResult["error"] != nil {
		t.Fatalf("after stopping the matching: %+v", l)
	}
}

// TestStatusDoesNotWaitForSlowChecks: GET /status is polled every few
// seconds, so it never waits for the file system: the free-space check of
// the transcode folder (statfs, which can spin up a disk on Unraid) and
// stopping an idle session (ffmpeg exit, removing its folder) happen in the
// background, and their outcome shows in a later status.
func TestStatusDoesNotWaitForSlowChecks(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.play(sesTok, item, 0)
	release := make(chan struct{})
	e.player.mu.Lock()
	for id := range e.player.sessions {
		e.player.idle = map[string]bool{id: true}
	}
	e.player.diskFull = true
	e.player.slowHook = func() { <-release }
	e.player.freeChecks = 0
	e.player.mu.Unlock()

	done := make(chan statusResp, 1)
	go func() { done <- e.status() }()
	select {
	case s := <-done:
		if len(s.Watching) != 0 || len(s.Problems) != 0 {
			t.Fatalf("first status: watching %+v problems %v; want none yet", s.Watching, s.Problems)
		}
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("GET /status waited for the free-space check or for stopping a session")
	}
	// While the check still runs, later polls do not start another one.
	e.status()
	close(release)
	e.api.Wait()
	if s := e.status(); !slices.Equal(s.Problems, []string{"transcode_dir_full"}) {
		t.Fatalf("problems after the check = %v; want transcode_dir_full", s.Problems)
	}
	e.player.mu.Lock()
	n := e.player.freeChecks
	e.player.mu.Unlock()
	if n != 1 {
		t.Fatalf("free-space checks = %d; want 1 (cached for a while)", n)
	}
}

func TestStatusConnectServerTooOld(t *testing.T) {
	e := newEnv(t)
	e.connect.status.Registered = true
	if s := e.status(); slices.Contains(s.Problems, "connect_server_too_old") {
		t.Fatalf("problems %v", s.Problems)
	}
	e.connect.status.LastError, e.connect.status.LastErrorDetail = connect.ErrCodeServerTooOld, "server_too_old"
	s := e.status()
	if !slices.Contains(s.Problems, "connect_server_too_old") || s.Connect.LastError != "server_too_old" {
		t.Fatalf("problems %v, connect %+v", s.Problems, s.Connect)
	}
}
