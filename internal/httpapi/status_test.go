package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
		Kind    string  `json:"kind"`
		H264    bool    `json:"h264"`
		HEVC    bool    `json:"hevc"`
		Speed4K float64 `json:"speed4k"`
		Mode    string  `json:"mode"`
	} `json:"hardware"`
	Connect *struct {
		Registered           bool       `json:"registered"`
		Address              string     `json:"address"`
		CertificateExpiresAt *time.Time `json:"certificateExpiresAt"`
		LastError            string     `json:"lastError"`
	} `json:"connect"`
	Scans []struct {
		LibraryID int64   `json:"libraryId"`
		Progress  float64 `json:"progress"`
	} `json:"scans"`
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
	if s.Hardware.Kind != "cpu" || !s.Hardware.H264 || s.Hardware.Mode != "auto" {
		t.Fatalf("hardware %+v", s.Hardware)
	}
	if s.Connect == nil || !s.Connect.Registered || s.Connect.Address != "192.168.1.10:8443" ||
		s.Connect.CertificateExpiresAt == nil {
		t.Fatalf("connect %+v", s.Connect)
	}
	if s.Watching == nil || s.Scans == nil || len(s.Watching) != 0 {
		t.Fatalf("watching %v scans %v: want empty lists", s.Watching, s.Scans)
	}
	e.adminDo("PUT", "/settings", map[string]any{"hardwareMode": "cpu"})
	if m := e.status().Hardware.Mode; m != "cpu" {
		t.Fatalf("mode %q", m)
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
			[]string{"connect_not_registered", "certificate_missing"}},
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
	t.Run("transcode folder full", func(t *testing.T) {
		e := newEnv(t)
		e.player.diskFull = true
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

func TestStatusEnrichment(t *testing.T) {
	e := newEnv(t)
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
