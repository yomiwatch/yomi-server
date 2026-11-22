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
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.nl" })
	e.setupAdmin()
	for i := range 5 {
		w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "fout-fout-fout"},
			withRemote("127.0.0.1:1"), withHeader("X-Forwarded-For", "10.0.0."+strconv.Itoa(i)))
		wantStatus(t, w, http.StatusUnauthorized)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "geheim-wachtwoord"},
		withRemote("127.0.0.1:1"), withHeader("X-Forwarded-For", "10.0.0.99"))
	wantStatus(t, w, http.StatusTooManyRequests)
}

func TestTVForwardedForOnlyFromPrivatePeerWithStartupCustomURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.nl" })
	// Publiek verbindingsadres: X-Forwarded-For is verzonnen.
	for i := range 5 {
		wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{},
			withRemote("203.0.113.5:1"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i))), 200)
	}
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{},
		withRemote("203.0.113.5:1"), withHeader("X-Forwarded-For", "192.168.1.99")), http.StatusTooManyRequests)

	// Zonder CustomURL bij het opstarten telt de instelling custom_url niet.
	e2 := newEnv(t)
	wantStatus(t, e2.adminDo("PUT", "/settings", map[string]string{"customUrl": "https://media.example.nl"}), 200)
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
		t.Fatalf("limiter heeft %d sleutels, max %d", n, maxLimiterEntries)
	}
}

// --- 2: ondertitels ---

func TestSubtitleExtractedOnceForConcurrentRequests(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	_, fileID := e.film("Alpha", probeH264, "")
	gate := make(chan struct{})
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-gate
		_, err := io.WriteString(w, "WEBVTT\n\n00:10.000 --> 00:11.000\nHallo\n")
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
	eventually(t, "extractie gestart", func() bool { return e.subCalls() == 1 })
	time.Sleep(50 * time.Millisecond) // geef de andere verzoeken de kans om (ten onrechte) te starten
	close(gate)
	wg.Wait()
	for _, w := range results {
		wantStatus(t, w, 200)
		if w.Body.String() != "WEBVTT\n\n00:10.000 --> 00:11.000\nHallo\n" {
			t.Fatalf("vtt = %q", w.Body)
		}
	}
	if n := e.subCalls(); n != 1 {
		t.Fatalf("ffmpeg %d keer gestart, wil 1", n)
	}
	// Daarna uit de cache.
	wantStatus(t, e.do(e.tv, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("niet uit de cache: %d extracties", n)
	}
}

func TestSubtitleExtractionsAreBounded(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	var files []int64
	for _, title := range []string{"A", "B", "C"} {
		_, f := e.film(title, probeH264, "")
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
	eventually(t, "twee extracties", func() bool { return cur.Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := e.subCalls(); n != 2 {
		t.Fatalf("%d extracties tegelijk gestart, max 2", n)
	}
	close(gate)
	wg.Wait()
	if peak.Load() != 2 || e.subCalls() != 3 {
		t.Fatalf("piek %d, totaal %d; wil 2 en 3", peak.Load(), e.subCalls())
	}
}

func TestSubtitleRequestCanceledExtractionContinues(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	_, fileID := e.film("Alpha", probeH264, "")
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
	eventually(t, "extractie gestart", func() bool { return e.subCalls() == 1 })
	cancel()
	<-done
	close(gate)
	e.api.Wait()
	if v, _ := extCtxErr.Load().(bool); v {
		t.Fatal("extractie hing aan de context van het verzoek")
	}
	wantStatus(t, e.do(e.tv, "GET", url, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("%d extracties, wil 1 (cache)", n)
	}
}

func TestPlayWithTextSubtitleStartsExtraction(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item, "subtitleIndex": 2}, withBearer(sesTok))
	wantStatus(t, w, 200)
	eventually(t, "extractie na /play", func() bool { return e.subCalls() == 1 })
	p := decodeBody[playResp](t, w)
	e.api.Wait()
	wantStatus(t, e.do(e.tv, "GET", p.Subtitles[0].URL, nil), 200)
	if n := e.subCalls(); n != 1 {
		t.Fatalf("%d extracties, wil 1", n)
	}
}

const probeTTML = `{"format":{"format_name":"mov,mp4","duration":"100.0"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"subtitle","codec_name":"ttml","tags":{"language":"nld"}},
{"index":2,"codec_type":"subtitle","codec_name":"mov_text","tags":{"language":"eng"}}]}`

func TestSubtitleListOnlyTextCodecs(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.film("Alpha", probeTTML, "")
	p := e.play(sesTok, item, 0)
	if len(p.Subtitles) != 1 || p.Subtitles[0].Index != 2 {
		t.Fatalf("ondertitels = %+v, wil alleen mov_text", p.Subtitles)
	}
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/subtitles/"+itoa(fileID)+"/1.vtt?t="+sesTok, nil), http.StatusNotFound)
}

// --- 5: nieuwe /play stopt de vorige ---

func TestNewPlayStopsPreviousSessionOfSameProfile(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	first := e.play(sesTok, item, 0)
	other := e.selectProfile(devTok, e.profile("Bob", false))
	bob := e.play(other, item, 0)

	second := e.play(sesTok, item, 600)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != first.SessionID {
		t.Fatalf("gestopt = %v, wil [%s]", e.player.stopped, first.SessionID)
	}
	wantStatus(t, e.do(e.tv, "GET", first.PlaylistURL, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.tv, "GET", second.PlaylistURL, nil), 200)
	wantStatus(t, e.do(e.tv, "GET", bob.PlaylistURL, nil), 200)
}

// --- 6: Host-controle en setup-limiet ---

func TestAdminHostCheck(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.CustomURL = "https://media.example.nl" })
	e.setupAdmin()
	for host, code := range map[string]int{
		"192.168.1.10:8096":     200,
		"[::1]:8096":            200,
		"localhost:8096":        200,
		"nas.local:8096":        200,
		"media.example.nl":      200,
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
			t.Errorf("Host %q: status %d, wil %d", host, w.Code, code)
		}
	}
	// Ook setup en login vallen eronder.
	w := e.do(e.admin, "POST", "/admin/api/v1/login", map[string]string{"password": "geheim-wachtwoord"},
		func(r *http.Request) { r.Host = "evil.example" })
	wantStatus(t, w, http.StatusForbidden)
	wantFout(t, w)
}

func TestSetupRateLimited(t *testing.T) {
	e := newEnv(t)
	for range 5 {
		wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "kort"}), http.StatusBadRequest)
	}
	w := e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "geheim-wachtwoord"})
	wantStatus(t, w, http.StatusTooManyRequests)
	wantStatus(t, e.do(e.admin, "POST", "/admin/api/v1/setup", map[string]string{"password": "geheim-wachtwoord"},
		withRemote("192.168.1.51:1")), http.StatusNoContent)
}
