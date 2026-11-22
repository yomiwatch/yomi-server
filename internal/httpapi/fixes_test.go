package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- 1: X-Forwarded-For ---

func TestAdminLoginIgnoresForwardedFor(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	e.setupAdmin()
	for i := range 5 {
		w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "wrong-wrong-wrong"},
			withRemote("127.0.0.1:1"), withHeader("X-Forwarded-For", "10.0.0."+strconv.Itoa(i)))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "secret-password"},
		withRemote("127.0.0.1:1"), withHeader("X-Forwarded-For", "10.0.0.99"))
	wantStatus(t, w, http.StatusTooManyRequests)
}

func TestTVForwardedForOnlyFromPrivatePeerWithStartupCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	// Public connection address: X-Forwarded-For is made up.
	for i := range 5 {
		wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("203.0.113.5:1"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i))), 200)
	}
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("203.0.113.5:1"), withHeader("X-Forwarded-For", "192.168.1.99")), http.StatusTooManyRequests)

	// Without CustomURL at startup the custom_url setting does not count.
	e2 := newEnv(t)
	wantStatus(t, e2.adminDo("PUT", "/settings", map[string]string{"customUrl": "https://media.example.com"}), 200)
	for i := range 5 {
		wantStatus(t, e2.do(e2.tv, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i))), 200)
	}
	wantStatus(t, e2.do(e2.tv, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.99")), http.StatusTooManyRequests)
}

func TestLimiterIsBounded(t *testing.T) {
	l := newLimiter()
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for i := range 3 * maxLimiterEntries {
		l.hit("ip-"+strconv.Itoa(i), 5, now)
	}
	if n := len(l.m); n > maxLimiterEntries {
		t.Fatalf("limiter has %d keys, max %d", n, maxLimiterEntries)
	}
}

// --- 2: subtitles ---

func TestSubtitleExtractedOnceForConcurrentRequests(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	_, fileID := e.movie("Alpha", probeH264, "")
	gate := make(chan struct{})
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-gate
		_, err := io.WriteString(w, "WEBVTT\n\n00:10.000 --> 00:11.000\nHello\n")
		return err
	}
	url := "/api/v1/subtitles/" + itoa(fileID) + "/2.vtt?t=" + sesTok
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 3)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = e.do(e.tv, "GET", url, nil)
		}()
	}
	eventually(t, "extraction started", func() bool { return e.subCalls() == 1 })
	time.Sleep(50 * time.Millisecond) // give the other requests the chance to (wrongly) start
	close(gate)
	wg.Wait()
	for _, w := range results {
		wantStatus(t, w, 200)
		if w.Body.String() != "WEBVTT\n\n00:10.000 --> 00:11.000\nHello\n" {
			t.Fatalf("vtt = %q", w.Body)
		}
	}
	if n := e.subCalls(); n != 1 {
		t.Fatalf("ffmpeg started %d times, want 1", n)
	}
	// After that from the cache.
	wantStatus(t, e.do(e.tv, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("not from the cache: %d extractions", n)
	}
}

func TestSubtitleExtractionsAreBounded(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	var files []int64
	for _, title := range []string{"A", "B", "C"} {
		_, f := e.movie(title, probeH264, "")
		files = append(files, f)
	}
	gate := make(chan struct{})
	var cur, peak atomic.Int32
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-gate
		cur.Add(-1)
		_, err := io.WriteString(w, "WEBVTT\n")
		return err
	}
	var wg sync.WaitGroup
	for _, f := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wantStatus(t, e.do(e.tv, "GET", "/api/v1/subtitles/"+itoa(f)+"/2.vtt?t="+sesTok, nil), 200)
		}()
	}
	eventually(t, "two extractions", func() bool { return cur.Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := e.subCalls(); n != 2 {
		t.Fatalf("%d extractions started at once, max 2", n)
	}
	close(gate)
	wg.Wait()
	if peak.Load() != 2 || e.subCalls() != 3 {
		t.Fatalf("peak %d, total %d; want 2 and 3", peak.Load(), e.subCalls())
	}
}

func TestSubtitleRequestCanceledExtractionContinues(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	_, fileID := e.movie("Alpha", probeH264, "")
	gate := make(chan struct{})
	var extCtxErr atomic.Value
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-gate
		extCtxErr.Store(ctx.Err() != nil)
		_, err := io.WriteString(w, "WEBVTT\n")
		return err
	}
	url := "/api/v1/subtitles/" + itoa(fileID) + "/2.vtt?t=" + sesTok
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- e.do(e.tv, "GET", url, nil, func(r *http.Request) { *r = *r.WithContext(ctx) })
	}()
	eventually(t, "extraction started", func() bool { return e.subCalls() == 1 })
	cancel()
	<-done
	close(gate)
	e.api.Wait()
	if v, _ := extCtxErr.Load().(bool); v {
		t.Fatal("extraction depended on the request context")
	}
	wantStatus(t, e.do(e.tv, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("%d extractions, want 1 (cache)", n)
	}
}

func TestPlayWithTextSubtitleStartsExtraction(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item, "subtitleIndex": 2}, withBearer(sesTok))
	wantStatus(t, w, 200)
	eventually(t, "extraction after /play", func() bool { return e.subCalls() == 1 })
	p := decodeBody[playResp](t, w)
	e.api.Wait()
	wantStatus(t, e.do(e.tv, "GET", p.Subtitles[0].URL, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("%d extractions, want 1", n)
	}
}

const probeTTML = `{"format":{"format_name":"mov,mp4","duration":"100.0"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"subtitle","codec_name":"ttml","tags":{"language":"nld"}},
{"index":2,"codec_type":"subtitle","codec_name":"mov_text","tags":{"language":"eng"}}]}`

func TestSubtitleListOnlyTextCodecs(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeTTML, "")
	p := e.play(sesTok, item, 0)
	if len(p.Subtitles) != 1 || p.Subtitles[0].Index != 2 {
		t.Fatalf("subtitles = %+v, want only mov_text", p.Subtitles)
	}
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/subtitles/"+itoa(fileID)+"/1.vtt?t="+sesTok, nil), http.StatusNotFound)
}

// --- 5: a new /play stops the previous one ---

func TestNewPlayStopsPreviousSessionOfSameProfile(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	first := e.play(sesTok, item, 0)
	other := e.selectProfile(devTok, e.profile("Bob", false))
	bob := e.play(other, item, 0)

	second := e.play(sesTok, item, 600)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != first.SessionID {
		t.Fatalf("stopped = %v, want [%s]", e.player.stopped, first.SessionID)
	}
	wantStatus(t, e.do(e.tv, "GET", first.PlaylistURL, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.tv, "GET", second.PlaylistURL, nil), 200)
	wantStatus(t, e.do(e.tv, "GET", bob.PlaylistURL, nil), 200)
}

// --- 6: Host check and setup limit ---

func TestAdminHostCheck(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	e.setupAdmin()
	for host, code := range map[string]int{
		"192.168.1.10:8096":     200,
		"[::1]:8096":            200,
		"localhost:8096":        200,
		"nas.local:8096":        200,
		"media.example.com":     200,
		"abc.s.yomi.watch:8096": 200,
		"tower:8096":            200,
		"Tower":                 200,
		"evil.example:8096":     http.StatusForbidden,
		"evil.example.com":      http.StatusForbidden,
		"192.168.1.10.nip.io":   http.StatusForbidden,
		"":                      http.StatusForbidden,
	} {
		w := e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(e.adminCookie),
			func(r *http.Request) { r.Host = host })
		if w.Code != code {
			t.Errorf("Host %q: status %d, want %d", host, w.Code, code)
		}
	}
	// Setup and login are covered too.
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "secret-password"},
		func(r *http.Request) { r.Host = "evil.example" })
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "host_not_allowed")
}

func TestSetupRateLimited(t *testing.T) {
	e := newEnv(t)
	for range 5 {
		wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "short"}), http.StatusBadRequest)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "secret-password"})
	wantStatus(t, w, http.StatusTooManyRequests)
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "secret-password"},
		withRemote("192.168.1.51:1")), http.StatusNoContent)
}
