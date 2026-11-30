package httpapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/play"
)

type playResp struct {
	SessionID    string  `json:"sessionId"`
	PlaylistURL  string  `json:"playlistUrl"`
	StartSeconds float64 `json:"startSeconds"`
	// ActualStart is a pointer so a missing field fails the tests.
	ActualStart *float64 `json:"actualStartSeconds"`
	DurationS   float64  `json:"durationS"`
	Decision    struct {
		Method     string `json:"method"`
		VideoCodec string `json:"videoCodec"`
		AudioCodec string `json:"audioCodec"`
	} `json:"decision"`
	Subtitles []struct {
		Index    int    `json:"index"`
		Language string `json:"language"`
		URL      string `json:"url"`
	} `json:"subtitles"`
}

// streamBase is the stream URL prefix of a session ("/api/v1/stream/<key>/<session>/").
func (p playResp) streamBase() string { return strings.TrimSuffix(p.PlaylistURL, "index.m3u8") }

// subURL is the URL of subtitle track index of a session.
func (p playResp) subURL(index int) string {
	return p.streamBase() + "subtitles/" + itoa(int64(index)) + ".vtt"
}

func (e *env) play(tok string, item int64, startS float64) playResp {
	e.t.Helper()
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": startS}, withBearer(tok))
	wantStatus(e.t, w, 200)
	return decodeBody[playResp](e.t, w)
}

func TestPlayReturnsPlaylistAndDecision(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")

	p := e.play(sesTok, item, 754.5)
	call := e.player.lastCall(t)
	if call.path != "/media/movies/Alpha.mkv" || call.startS != 754.5 || call.d.Method != "remux" {
		t.Fatalf("Start call = %+v", call)
	}
	// A key of this session in the URL, never the session token.
	if p.SessionID == "" || !regexp.MustCompile(`^/api/v1/stream/[0-9a-f]{64}/`+p.SessionID+`/index\.m3u8$`).MatchString(p.PlaylistURL) ||
		strings.Contains(p.PlaylistURL, sesTok) {
		t.Fatalf("playlistUrl = %q", p.PlaylistURL)
	}
	if p.Decision.Method != "remux" || p.Decision.VideoCodec != "copy" || p.StartSeconds != 754.5 || p.DurationS != 6000 {
		t.Fatalf("response = %+v", p)
	}
	// Only text subtitles, under the session's stream URL.
	_ = fileID
	if len(p.Subtitles) != 1 || p.Subtitles[0].Index != 2 || p.Subtitles[0].URL != p.subURL(2) {
		t.Fatalf("subtitles = %+v", p.Subtitles)
	}

	// Playlist and segment via the URL (no Authorization header).
	w := e.do(e.h, "GET", p.PlaylistURL, nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "application/vnd.apple.mpegurl" || !strings.HasPrefix(w.Body.String(), "#EXTM3U") {
		t.Fatalf("playlist: %s %q", ct, w.Body)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("playlist without Allow-Origin")
	}
	seg := strings.TrimSuffix(p.PlaylistURL, "index.m3u8") + "seg0.m4s"
	w = e.do(e.h, "GET", seg, nil)
	wantStatus(t, w, 200)
	if w.Body.String() != "segment" {
		t.Fatalf("segment = %q", w.Body)
	}
	wantStatus(t, e.do(e.h, "GET", strings.TrimSuffix(p.PlaylistURL, "index.m3u8")+"..%2f..%2fetc", nil), http.StatusNotFound)
}

func TestPlayRefusesProblemFiles(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	broken, _ := e.movie("Broken", "", "ffprobe failed")
	audioOnly, _ := e.movie("Sound", probeNoVideo, "")
	for _, item := range []int64{broken, audioOnly} {
		w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
		wantStatus(t, w, http.StatusConflict)
		wantError(t, w, "file_unreadable")
	}
	if len(e.player.calls) != 0 {
		t.Fatal("player.Start called for a problem file")
	}
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": 999}, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": broken, "startSeconds": -1}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_start_position")
}

func TestPlayBusyAndNotReady(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.startErr = play.ErrBusy
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantError(t, w, "transcoder_busy")

	e.player.startErr = nil
	e.player.readyErr = errors.New("ffmpeg stopped")
	w = e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "ffmpeg_failed")
	// One new attempt with a heavier step; both sessions stopped.
	if e.player.startCount() != 2 || len(e.player.stopped) != 2 {
		t.Fatalf("starts = %d, stopped = %v", e.player.startCount(), e.player.stopped)
	}
}

// ffmpeg often adds segments within the same second as the client's first
// playlist fetch (a fast remux). Last-Modified has one-second precision, so
// a revalidation would get 304 and the player would keep the stale
// playlist and stall at its end. The playlist never answers 304.
func TestStreamPlaylistNeverNotModified(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	playlist := filepath.Join(e.player.dir, p.SessionID, "index.m3u8")
	if err := os.WriteFile(playlist, []byte("#EXTM3U\nseg0.m4s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := e.do(e.h, "GET", p.PlaylistURL, nil)
	wantStatus(t, first, 200)
	if lm := first.Header().Get("Last-Modified"); lm != "" {
		t.Errorf("playlist has Last-Modified %q; a revalidation within the same second would get 304", lm)
	}
	updated := "#EXTM3U\nseg0.m4s\nseg1.m4s\n"
	if err := os.WriteFile(playlist, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	w := e.do(e.h, "GET", p.PlaylistURL, nil, withHeader("If-Modified-Since", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)))
	wantStatus(t, w, 200)
	if w.Body.String() != updated {
		t.Errorf("body = %q, want the updated playlist", w.Body.String())
	}
}

func TestStreamNeedsSessionKey(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	tail := "/" + p.SessionID + "/index.m3u8"

	// Tokens are no keys: neither the session nor the device token works.
	for _, tok := range []string{sesTok, devTok, strings.Repeat("0", 64)} {
		w := e.do(e.h, "GET", "/api/v1/stream/"+tok+tail, nil)
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "session_not_found")
	}
	// The key of another session does not open this one.
	dev2 := e.pair("Bedroom")
	ses2 := e.selectProfile(dev2, e.profile("Cas"))
	p2 := e.play(ses2, item, 0)
	key2 := strings.Split(p2.PlaylistURL, "/")[4]
	wantStatus(t, e.do(e.h, "GET", "/api/v1/stream/"+key2+tail, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "DELETE", "/api/v1/play/"+p.SessionID, nil, withBearer(ses2)), http.StatusNotFound)
	// The session's own URLs work, also after the session token expired or
	// was revoked (e.g. a PIN change): the key belongs to the session.
	wantStatus(t, e.do(e.h, "GET", p.PlaylistURL, nil), 200)
	wantStatus(t, e.do(e.h, "GET", p.subURL(2), nil), 200)
}

func TestStopPlay(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	wantStatus(t, e.do(e.h, "DELETE", "/api/v1/play/"+p.SessionID, nil, withBearer(sesTok)), http.StatusNoContent)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != p.SessionID {
		t.Fatalf("stopped = %v", e.player.stopped)
	}
	wantStatus(t, e.do(e.h, "GET", p.PlaylistURL, nil), http.StatusNotFound)
}

func TestPlayFailedRecordsSignature(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	fail := func(session string) {
		t.Helper()
		wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+session+"/failed", map[string]string{"stage": "video"}, withBearer(sesTok)), http.StatusNoContent)
	}
	count := func() int {
		t.Helper()
		var sig string
		var n int
		if err := e.db.QueryRow(`SELECT signature, count FROM play_failures`).Scan(&sig, &n); err != nil {
			t.Fatal(err)
		}
		if sig != "h264" {
			t.Fatalf("signature = %q", sig)
		}
		return n
	}
	p := e.play(sesTok, item, 0)
	fail(p.SessionID)
	fail(p.SessionID) // the same session counts once
	if n := count(); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	// One report is no proof yet: remux again.
	p = e.play(sesTok, item, 0)
	if d := e.player.lastCall(t).d; d.Method != "remux" {
		t.Fatalf("after one report method = %q", d.Method)
	}
	fail(p.SessionID)
	if n := count(); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
	// Next attempt: transcode video.
	p = e.play(sesTok, item, 0) // stops the previous session
	if d := e.player.lastCall(t).d; d.Method != "video" {
		t.Fatalf("after two reports method = %q", d.Method)
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "x"}, withBearer(sesTok)), http.StatusBadRequest)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/unknown/failed", map[string]string{}, withBearer(sesTok)), http.StatusNotFound)
}

func TestSubtitlesNeedSessionKey(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)

	w := e.do(e.h, "GET", p.Subtitles[0].URL, nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "text/vtt; charset=utf-8" || !strings.HasPrefix(w.Body.String(), "WEBVTT") {
		t.Fatalf("vtt: %s %q", ct, w.Body)
	}
	if len(e.subs) != 1 || e.subs[0] != 2 {
		t.Fatalf("converted track = %v", e.subs)
	}
	_, _ = devTok, fileID
	w = e.do(e.h, "GET", "/api/v1/stream/"+sesTok+"/"+p.SessionID+"/subtitles/2.vtt", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "session_not_found")
	w = e.do(e.h, "GET", p.subURL(3), nil) // PGS
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "subtitle_is_image")
	w = e.do(e.h, "GET", p.subURL(0), nil) // video
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "subtitle_not_found")
	w = e.do(e.h, "GET", p.streamBase()+"subtitles/x.vtt", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "subtitle_not_found")
	// Once the session stops, its subtitle URLs stop too.
	wantStatus(t, e.do(e.h, "DELETE", "/api/v1/play/"+p.SessionID, nil, withBearer(sesTok)), http.StatusNoContent)
	wantStatus(t, e.do(e.h, "GET", p.Subtitles[0].URL, nil), http.StatusNotFound)
}

func TestPlayWarningsHaveCodes(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	w := e.do(e.h, "POST", "/api/v1/play", playBody(item, 9), withBearer(sesTok))
	wantStatus(t, w, 200)
	p := decodeBody[struct {
		Decision struct {
			Warnings []struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"warnings"`
		} `json:"decision"`
	}](t, w)
	if ws := p.Decision.Warnings; len(ws) != 1 || ws[0].Code != "subtitle_track_missing" || ws[0].Message == "" {
		t.Fatalf("warnings = %+v", ws)
	}
}

// fakeStartProbe answers SourceKeyframe and OutputKeyframe.
type fakeStartProbe struct {
	mu          sync.Mutex
	source      float64
	output      float64
	sourceErr   error
	sourceDelay time.Duration
	sourceCalls []string
	outputCalls []string
}

func (f *fakeStartProbe) SourceKeyframe(ctx context.Context, path string, t float64) (float64, error) {
	f.mu.Lock()
	f.sourceCalls = append(f.sourceCalls, fmt.Sprintf("%s@%v", path, t))
	d, v, err := f.sourceDelay, f.source, f.sourceErr
	f.mu.Unlock()
	if d > 0 {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(d):
		}
	}
	return v, err
}

func (f *fakeStartProbe) OutputKeyframe(_ context.Context, initPath, segPath string) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outputCalls = append(f.outputCalls, filepath.Base(initPath)+"+"+filepath.Base(segPath))
	return f.output, nil
}

func (f *fakeStartProbe) calls() (src, out []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sourceCalls), slices.Clone(f.outputCalls)
}

func (f *fakeStartProbe) reset() {
	f.mu.Lock()
	f.sourceCalls, f.outputCalls = nil, nil
	f.mu.Unlock()
}

func TestPlayActualStartSeconds(t *testing.T) {
	fp := &fakeStartProbe{source: 750.25, output: 0.08}
	e := newEnv(t, func(c *Config) { c.StartProbe = fp })
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")

	// Remux: stream time 0 is the source keyframe minus where it is in the stream.
	p := e.play(sesTok, item, 754.5)
	if p.StartSeconds != 754.5 || p.ActualStart == nil || math.Abs(*p.ActualStart-750.17) > 1e-9 {
		t.Fatalf("remux: startSeconds %v, actualStartSeconds %v", p.StartSeconds, p.ActualStart)
	}
	if src, out := fp.calls(); !slices.Equal(src, []string{"/media/movies/Alpha.mkv@754.5"}) || !slices.Equal(out, []string{"init.mp4+seg0.m4s"}) {
		t.Fatalf("calls %v %v", src, out)
	}

	// From the beginning: 0, without looking anything up.
	fp.reset()
	if p := e.play(sesTok, item, 0); p.ActualStart == nil || *p.ActualStart != 0 {
		t.Fatalf("start 0: actual %v", p.ActualStart)
	}
	if src, out := fp.calls(); len(src)+len(out) != 0 {
		t.Fatalf("start 0 looked up %v %v", src, out)
	}

	// Lookup failed: the requested start.
	fp.sourceErr = errors.New("ffprobe failed")
	if p := e.play(sesTok, item, 754.5); p.ActualStart == nil || *p.ActualStart != 754.5 {
		t.Fatalf("lookup failed: actual %v", p.ActualStart)
	}
	fp.sourceErr = nil

	// Lookup too slow: bounded, then the requested start.
	fp.sourceDelay = time.Minute
	begin := time.Now()
	if p := e.play(sesTok, item, 754.5); p.ActualStart == nil || *p.ActualStart != 754.5 {
		t.Fatalf("slow lookup: actual %v", p.ActualStart)
	}
	if took := time.Since(begin); took > startProbeTimeout+2*time.Second {
		t.Fatalf("slow lookup took %v", took)
	}
	fp.sourceDelay = 0

	// Video transcode (burning in PGS): ffmpeg decodes up to startSeconds.
	fp.reset()
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": 754.5, "subtitleIndex": 3}, withBearer(sesTok))
	wantStatus(t, w, 200)
	p = decodeBody[playResp](t, w)
	if p.Decision.Method != "video" || p.ActualStart == nil || *p.ActualStart != 754.5 {
		t.Fatalf("transcode: method %s, actual %v", p.Decision.Method, p.ActualStart)
	}
	if src, out := fp.calls(); len(src)+len(out) != 0 {
		t.Fatalf("transcode looked up %v %v", src, out)
	}
}

// The source lookup runs while ffmpeg starts, not after it.
func TestPlayStartProbeRunsConcurrently(t *testing.T) {
	fp := &fakeStartProbe{source: 10, output: 0}
	e := newEnv(t, func(c *Config) { c.StartProbe = fp })
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	var during []string
	e.player.startHook = func() {
		time.Sleep(200 * time.Millisecond) // ffmpeg starting
		during, _ = fp.calls()
	}
	e.play(sesTok, item, 12)
	if len(during) != 1 {
		t.Fatalf("source lookup not started before the stream was ready: %v", during)
	}
}

// Segments and the init segment are never cached (a cache hit would inflate
// the client's throughput estimate); the playlist keeps no-cache.
func TestStreamCacheHeaders(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	if err := os.WriteFile(filepath.Join(e.player.dir, p.SessionID, "init.mp4"), []byte("init"), 0o644); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"index.m3u8": "no-cache", "seg0.m4s": "no-store", "init.mp4": "no-store"} {
		w := e.do(e.h, "GET", p.streamBase()+file, nil)
		wantStatus(t, w, 200)
		if cc := w.Header().Get("Cache-Control"); cc != want {
			t.Errorf("%s: Cache-Control = %q, want %q", file, cc, want)
		}
	}
}
