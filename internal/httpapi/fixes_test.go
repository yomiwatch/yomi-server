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

	"github.com/yomiwatch/yomi-server/internal/play"
)

// --- 1: X-Forwarded-For ---

// X-Forwarded-For from a peer that is not a trusted proxy cannot spread
// login attempts over made-up clients: such requests are refused outright
// (adminLocal).
func TestAdminLoginIgnoresForwardedFor(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	e.setupAdmin()
	for i := range 6 {
		w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"),
			withRemote("127.0.0.1:1"), withHeader("X-Forwarded-For", "10.0.0."+strconv.Itoa(i)))
		wantStatus(t, w, http.StatusForbidden)
	}
}

func TestTVForwardedForOnlyFromPrivatePeerWithStartupCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	// Public connection address: X-Forwarded-For is made up.
	for i := range 5 {
		wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("203.0.113.5:1"), withHost("media.example.com"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i))), 200)
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("203.0.113.5:1"), withHost("media.example.com"), withHeader("X-Forwarded-For", "192.168.1.99")), http.StatusTooManyRequests)

	// Without CustomURL at startup the custom_url setting does not count.
	e2 := newEnv(t)
	e2.internetOn(8098) // X-Forwarded-For from the peer counts as outside
	wantStatus(t, e2.adminDo("PUT", "/settings", map[string]string{"customUrl": "https://media.example.com"}), 200)
	for i := range 5 {
		wantStatus(t, e2.do(e2.h, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i)), withTLS), 200)
	}
	wantStatus(t, e2.do(e2.h, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.99"), withTLS), http.StatusTooManyRequests)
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
	item, _ := e.movie("Alpha", probeH264, "")
	gate := make(chan struct{})
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-gate
		_, err := io.WriteString(w, "WEBVTT\n\n00:10.000 --> 00:11.000\nHello\n")
		return err
	}
	url := e.play(sesTok, item, 0).subURL(2)
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 3)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = e.do(e.h, "GET", url, nil)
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
	wantStatus(t, e.do(e.h, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("not from the cache: %d extractions", n)
	}
}

func TestSubtitleExtractionsAreBounded(t *testing.T) {
	e := newEnv(t)
	// One session per device: three devices, each playing another file.
	var urls []string
	for _, title := range []string{"A", "B", "C"} {
		item, _ := e.movie(title, probeH264, "")
		dev := e.pair("TV " + title)
		urls = append(urls, e.play(e.selectProfile(dev, e.profile("P"+title)), item, 0).subURL(2))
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
	for _, u := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wantStatus(t, e.do(e.h, "GET", u, nil), 200)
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
	item, _ := e.movie("Alpha", probeH264, "")
	gate := make(chan struct{})
	var extCtxErr atomic.Value
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-gate
		extCtxErr.Store(ctx.Err() != nil)
		_, err := io.WriteString(w, "WEBVTT\n")
		return err
	}
	url := e.play(sesTok, item, 0).subURL(2)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- e.do(e.h, "GET", url, nil, func(r *http.Request) { *r = *r.WithContext(ctx) })
	}()
	eventually(t, "extraction started", func() bool { return e.subCalls() == 1 })
	cancel()
	<-done
	close(gate)
	e.api.Wait()
	if v, _ := extCtxErr.Load().(bool); v {
		t.Fatal("extraction depended on the request context")
	}
	wantStatus(t, e.do(e.h, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("%d extractions, want 1 (cache)", n)
	}
}

func TestPlayWithTextSubtitleStartsExtraction(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "subtitleIndex": 2}, withBearer(sesTok))
	wantStatus(t, w, 200)
	eventually(t, "extraction after /play", func() bool { return e.subCalls() == 1 })
	p := decodeBody[playResp](t, w)
	e.api.Wait()
	wantStatus(t, e.do(e.h, "GET", p.Subtitles[0].URL, nil), 200)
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
	_ = fileID
	wantStatus(t, e.do(e.h, "GET", p.subURL(1), nil), http.StatusNotFound)
}

// --- 5: a new /play stops the previous one ---

func TestNewPlayStopsPreviousSessionOfDevice(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	// Another device keeps its session.
	dev2 := e.pair("Bedroom")
	elsewhere := e.play(e.selectProfile(dev2, e.profile("Cas")), item, 0)

	first := e.play(sesTok, item, 0)
	second := e.play(sesTok, item, 600)
	// Another profile on the same TV: that TV plays one thing at a time.
	bob := e.play(e.selectProfile(devTok, e.profile("Bob")), item, 0)
	if len(e.player.stopped) != 2 || e.player.stopped[0] != first.SessionID || e.player.stopped[1] != second.SessionID {
		t.Fatalf("stopped = %v, want [%s %s]", e.player.stopped, first.SessionID, second.SessionID)
	}
	wantStatus(t, e.do(e.h, "GET", first.PlaylistURL, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", second.PlaylistURL, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", bob.PlaylistURL, nil), 200)
	wantStatus(t, e.do(e.h, "GET", elsewhere.PlaylistURL, nil), 200)
}

func TestParallelPlaysOfOneDeviceLeaveOneSession(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.startHook = func() { time.Sleep(5 * time.Millisecond) } // widen the race
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
			wantStatus(t, w, 200)
		}()
	}
	wg.Wait()
	e.player.mu.Lock()
	running := len(e.player.sessions)
	e.player.mu.Unlock()
	if running != 1 {
		t.Fatalf("%d sessions running after 10 parallel starts, want 1", running)
	}
}

func TestTooManySessionsIsBusy(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.startErr = play.ErrTooManySessions
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantError(t, w, "transcoder_busy")
}

// --- 6: Host check and setup limit ---

func TestAdminHostCheck(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.com" })
	e.setupAdmin()
	for host, code := range map[string]int{
		"192.168.1.10:8096": 200,
		"[::1]:8096":        200,
		"localhost:8096":    200,
		"nas.local:8096":    200,
		// The custom URL's host is the user's proxy: from outside, so
		// the admin gate refuses it (TestAdminGateThroughCustomProxy).
		"media.example.com":     http.StatusForbidden,
		"abc.s.yomi.watch:8096": 200,
		"tower:8096":            200,
		"Tower":                 200,
		"evil.example:8096":     http.StatusForbidden,
		"evil.example.com":      http.StatusForbidden,
		"192.168.1.10.nip.io":   http.StatusForbidden,
		"":                      http.StatusForbidden,
	} {
		w := e.do(e.h, "GET", "/admin/api/v1/status", nil, withCookie(e.adminCookie),
			func(r *http.Request) { r.Host = host })
		if w.Code != code {
			t.Errorf("Host %q: status %d, want %d", host, w.Code, code)
		}
	}
	// Setup and the sign-in are covered too.
	w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"),
		func(r *http.Request) { r.Host = "evil.example" })
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "host_not_allowed")
	w = e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"),
		func(r *http.Request) { r.Host = "evil.example" })
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "host_not_allowed")
}

func TestSetupRateLimited(t *testing.T) {
	e := newEnv(t)
	for range 5 {
		wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("short")), http.StatusBadRequest)
	}
	w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"))
	wantStatus(t, w, http.StatusTooManyRequests)
	wantStatus(t, e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"),
		withRemote("192.168.1.51:1")), http.StatusCreated)
}

// --- Security: a guessing device cannot lock the owner out ---

func TestAdminLockoutDoesNotBlockOtherAddresses(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	attacker := withRemote("192.168.2.66:1")
	// Ten wrong passwords from one address (within the per-address limit).
	for i := range 10 {
		w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "wrong-wrong-wrong"), attacker)
		wantStatus(t, w, http.StatusUnauthorized)
		if i%5 == 4 {
			e.clock.add(time.Minute)
		}
	}
	w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), attacker)
	wantStatus(t, w, http.StatusTooManyRequests)
	// The owner, from another address, still signs in.
	w = e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), withRemote("192.168.2.10:1"))
	wantStatus(t, w, http.StatusOK)
}

func TestAdminLoginLimitPerIPv6Network(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	// Every attempt from another address in the same /64.
	for i := range 5 {
		w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "wrong-wrong-wrong"),
			withRemote("[fd00:1:2:3::"+strconv.Itoa(i+1)+"]:1"))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), withRemote("[fd00:1:2:3::99]:1"))
	wantStatus(t, w, http.StatusTooManyRequests)
	// Another /64 is another client.
	w = e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), withRemote("[fd00:1:2:4::1]:1"))
	wantStatus(t, w, http.StatusOK)
}

func TestClientKey(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.5":        "192.168.1.5",
		"fd00:1:2:3:aaaa::1": "fd00:1:2:3::/64",
		"::ffff:192.168.1.5": "::ffff:192.168.1.5",
		"not an address":     "not an address",
		"2001:db8::1%eth0":   "2001:db8::/64",
	} {
		if got := clientKey(in); got != want {
			t.Errorf("clientKey(%q) = %q, want %q", in, got, want)
		}
	}
}
