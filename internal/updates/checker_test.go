package updates

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestCheckerUserAgentOnly(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if got := r.Header.Get("User-Agent"); got != "yomi-server/0.1.0" {
			t.Errorf("User-Agent = %q", got)
		}
		if len(r.Cookies()) != 0 || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("request carries cookies or credentials")
		}
		if r.URL.RawQuery != "" {
			t.Errorf("query = %q", r.URL.RawQuery)
		}
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet()}
	if _, ok := c.Latest(); ok {
		t.Fatal("Latest ok before first fetch")
	}
	c.check(context.Background())
	v, ok := c.Latest()
	if !ok || v.Stable.Version != "0.2.0" {
		t.Fatalf("Latest = %+v, %v", v, ok)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("hits = %d", hits)
	}
}

func TestCheckerDisabledFetchesNothing(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	enabled := true
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet(), Enabled: func(context.Context) bool { return enabled }}
	c.check(context.Background())
	if _, ok := c.Latest(); !ok {
		t.Fatal("expected result while enabled")
	}
	enabled = false
	if _, ok := c.Latest(); ok {
		t.Fatal("Latest must be false when disabled")
	}
	before := atomic.LoadInt32(&hits)
	c.check(context.Background())
	if atomic.LoadInt32(&hits) != before {
		t.Fatal("fetched while disabled")
	}
}

func TestCheckerKeepsLastGoodOnFailure(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.Write([]byte(sample))
		case 1:
			http.Error(w, "boom", 500)
		case 2:
			w.Write([]byte("{garbage"))
		}
	}))
	defer srv.Close()
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet()}
	c.check(context.Background())
	for _, m := range []int32{1, 2} {
		mode.Store(m)
		c.check(context.Background())
		v, ok := c.Latest()
		if !ok || v.Stable.Version != "0.2.0" {
			t.Fatalf("mode %d: Latest = %+v, %v", m, v, ok)
		}
	}
}

func TestCheckerFailureBeforeSuccess(t *testing.T) {
	c := &Checker{URL: "http://127.0.0.1:1/", Version: "0.1.0", Log: quiet()}
	c.check(context.Background())
	if _, ok := c.Latest(); ok {
		t.Fatal("no result expected")
	}
}

func TestCheckerBodyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sample[:len(sample)-1]))
		w.Write(make([]byte, 70<<10))
	}))
	defer srv.Close()
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet()}
	c.check(context.Background())
	if _, ok := c.Latest(); ok {
		t.Fatal("oversized body must be rejected")
	}
}

func TestCheckerRunSchedule(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sample)) }))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var waits []time.Duration
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet(),
		Jitter: func() time.Duration { return 30 * time.Minute },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			waits = append(waits, d)
			if len(waits) == 3 {
				cancel()
				return false
			}
			return true
		}}
	c.Run(ctx)
	want := []time.Duration{time.Minute, 24*time.Hour + 30*time.Minute, 24*time.Hour + 30*time.Minute}
	if len(waits) != 3 {
		t.Fatalf("waits = %v", waits)
	}
	for i := range want {
		if waits[i] != want[i] {
			t.Errorf("waits[%d] = %v, want %v", i, waits[i], want[i])
		}
	}
	if _, ok := c.Latest(); !ok {
		t.Fatal("expected a result after Run")
	}
}

func TestCheckerLogsRepeatedFailureOnce(t *testing.T) {
	var buf bytes.Buffer
	c := &Checker{URL: "http://127.0.0.1:1/", Version: "0.1.0", Log: slog.New(slog.NewTextHandler(&buf, nil))}
	for i := 0; i < 3; i++ {
		c.check(context.Background())
	}
	if n := strings.Count(buf.String(), "update check failed"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf.String())
	}
}

// After a failed fetch the next try is in an hour; while the check is off
// the setting is looked at every few minutes, so turning it back on fetches
// soon; after a success the next fetch is a day later.
func TestCheckerRunRetriesAndReenable(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "boom", 500)
			return
		}
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	enabled := true
	var waits []time.Duration
	c := &Checker{URL: srv.URL, Version: "0.1.0", Log: quiet(),
		Enabled: func(context.Context) bool { return enabled },
		Jitter:  func() time.Duration { return 0 },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			waits = append(waits, d)
			switch len(waits) {
			case 2: // after the first (failed) fetch: turn the check off
				enabled = false
			case 3: // off: turn it on again, the server works now
				enabled = true
				fail.Store(false)
			case 4:
				cancel()
				return false
			}
			return true
		}}
	c.Run(ctx)
	want := []time.Duration{time.Minute, time.Hour, 5 * time.Minute, 24 * time.Hour}
	if len(waits) != len(want) {
		t.Fatalf("waits = %v, want %v", waits, want)
	}
	for i := range want {
		if waits[i] != want[i] {
			t.Errorf("waits[%d] = %v, want %v", i, waits[i], want[i])
		}
	}
	if _, ok := c.Latest(); !ok {
		t.Fatal("expected a result after turning the check back on")
	}
}
