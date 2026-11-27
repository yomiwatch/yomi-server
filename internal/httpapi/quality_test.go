package httpapi

import (
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

// A 4K H.264 source of 40 Mbit/s with FLAC stereo: copied at home, under a
// limit transcoded with AAC stereo (192 kbit/s).
const probe4K40 = `{"format":{"format_name":"matroska,webm","duration":"6000.0","bit_rate":"40000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":3840,"height":2160,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"flac","channels":2,"disposition":{"default":1}}]}`

// The same at 15 Mbit/s.
const probe4K15 = `{"format":{"format_name":"matroska,webm","duration":"6000.0","bit_rate":"15000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":3840,"height":2160,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"flac","channels":2,"disposition":{"default":1}}]}`

// A 1080p H.264 source of 6 Mbit/s with AAC.
const probe1080p6 = `{"format":{"format_name":"matroska,webm","duration":"6000.0","bit_rate":"6000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"disposition":{"default":1}}]}`

// MPEG-2 video no TV takes: always a video transcode.
const probeMPEG2 = `{"format":{"format_name":"mpegts","duration":"6000.0","bit_rate":"10000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"mpeg2video","width":1920,"height":1080,"r_frame_rate":"25/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"disposition":{"default":1}}]}`

const remoteAddr = "203.0.113.7:1"

type qualityResp struct {
	SessionID string `json:"sessionId"`
	Decision  struct {
		Method  string `json:"method"`
		Quality *struct {
			Height int `json:"height"`
			Kbps   int `json:"kbps"`
		} `json:"quality"`
	} `json:"decision"`
}

// remoteEnv: internet access on (public clients reach the TV port) and the
// upload setting (0 = not set).
func remoteEnv(t *testing.T, uploadMbps int) *env {
	t.Helper()
	e := newEnv(t)
	e.internetOn(8098)
	if uploadMbps > 0 {
		wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"uploadMbps": uploadMbps}), http.StatusOK)
	}
	return e
}

// viewer pairs a new TV and returns a session token for profile.
func (e *env) viewer(name string, profile int64) string {
	e.t.Helper()
	return e.selectProfile(e.pair(name), profile)
}

// playOK plays and decodes; the request must succeed.
func (e *env) playOK(tok string, item int64, remote string, extra map[string]any) qualityResp {
	e.t.Helper()
	body := map[string]any{"itemId": item}
	for k, v := range extra {
		body[k] = v
	}
	w := e.do(e.h, "POST", "/api/v1/play", body, withBearer(tok), withRemote(remote), withTLS)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[qualityResp](e.t, w)
}

func parseProbe(t *testing.T, s string) probe.Info {
	t.Helper()
	info, err := probe.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestRemotePlayIsLimited(t *testing.T) {
	e := remoteEnv(t, 10) // budget 8000
	tok := e.viewer("Friend", e.profile("Anna"))
	item, _ := e.movie("Big", probe4K40, "")
	p := e.playOK(tok, item, remoteAddr, nil)
	// 1080p needs 8000 + 192 > 8000, so 720p.
	if p.Decision.Method != "video" || p.Decision.Quality == nil || *p.Decision.Quality != (struct {
		Height int `json:"height"`
		Kbps   int `json:"kbps"`
	}{720, 4192}) {
		t.Fatalf("decision = %+v quality %+v", p.Decision, p.Decision.Quality)
	}
	if c := e.player.lastCall(t); c.d.VideoKbps != 4000 || c.d.OutHeight != 720 {
		t.Fatalf("Start decision = %+v", c.d)
	}
}

func TestRemoteRemuxWhenItFits(t *testing.T) {
	e := remoteEnv(t, 50)
	tok := e.viewer("Friend", e.profile("Anna"))
	item, _ := e.movie("Fits", probe1080p6, "")
	p := e.playOK(tok, item, remoteAddr, nil)
	if p.Decision.Method != "remux" || p.Decision.Quality != nil {
		t.Fatalf("decision = %+v", p.Decision)
	}
}

func TestRemoteStartsShareTheUpload(t *testing.T) {
	e := remoteEnv(t, 20) // budget 16000
	// Room for three remote transcodes: this test is about the budget.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"maxTranscodes": 4}), http.StatusOK)
	prof := e.profile("Anna")
	toks := map[string]string{}
	for _, n := range []string{"A", "B", "C", "D"} {
		toks[n] = e.viewer("TV "+n, prof)
	}
	small, _ := e.movie("Small", probeH264, "") // 5 Mbit/s 1080p
	big, _ := e.movie("Big", probe4K40, "")

	a := e.playOK(toks["A"], small, remoteAddr, nil)
	if a.Decision.Method != "remux" {
		t.Fatalf("A = %+v", a.Decision)
	}
	b := e.playOK(toks["B"], big, remoteAddr, nil)
	// B's limit is 16000 − 5000 = 11000: 1080p (8000 + 192) fits.
	if b.Decision.Quality == nil || b.Decision.Quality.Height != 1080 || b.Decision.Quality.Kbps != 8192 {
		t.Fatalf("B = %+v %+v", b.Decision, b.Decision.Quality)
	}

	// C and D start at the same moment; Start blocks until both are in, so
	// neither has a stored record while the other decides.
	var arrived sync.WaitGroup
	arrived.Add(2)
	e.player.startHook = func() {
		arrived.Done()
		done := make(chan struct{})
		go func() { arrived.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	res := make([]qualityResp, 2)
	var wg sync.WaitGroup
	for i, n := range []string{"C", "D"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": big}, withBearer(toks[n]), withRemote(remoteAddr), withTLS)
			if w.Code != http.StatusOK {
				t.Errorf("%s: %d %s", n, w.Code, w.Body)
				return
			}
			res[i] = decodeBody[qualityResp](t, w)
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	// 16000 − 13192 = 2808 left: the first gets 480p (1800 + 192); the
	// second has 816 left, below the lowest step, and still gets 360p.
	var heights []int
	sum := 5000 + 8192
	floor := 0
	for _, r := range res {
		if r.Decision.Quality == nil {
			t.Fatalf("C/D = %+v", r.Decision)
		}
		heights = append(heights, r.Decision.Quality.Height)
		if r.Decision.Quality.Height == 360 {
			floor++
			continue
		}
		sum += r.Decision.Quality.Kbps
	}
	if sum > 16000 || floor != 1 || !(heights[0] == 480 || heights[1] == 480) {
		t.Fatalf("C/D heights %v, sum without the floor %d", heights, sum)
	}
	e.api.remoteMu.Lock()
	n := len(e.api.remoteReserved)
	e.api.remoteMu.Unlock()
	if n != 0 {
		t.Fatalf("reservations left: %d", n)
	}
}

func TestStoppedRemoteSessionFreesBudget(t *testing.T) {
	e := remoteEnv(t, 20) // budget 16000
	// Room for remote transcodes: this test is about the budget.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"maxTranscodes": 4}), http.StatusOK)
	prof := e.profile("Anna")
	ta, tb := e.viewer("TV A", prof), e.viewer("TV B", prof)
	small, _ := e.movie("Small", probeH264, "") // 5000
	mid, _ := e.movie("Mid", probe4K15, "")     // 15000: fits 16000, not 11000

	a := e.playOK(ta, small, remoteAddr, nil)
	if b := e.playOK(tb, mid, remoteAddr, nil); b.Decision.Method != "video" {
		t.Fatalf("B with A running = %+v", b.Decision)
	}
	// A stops: B gets the full budget again.
	wantStatus(t, e.do(e.h, "DELETE", "/api/v1/play/"+a.SessionID, nil, withBearer(ta), withRemote(remoteAddr), withTLS), http.StatusNoContent)
	if b := e.playOK(tb, mid, remoteAddr, nil); b.Decision.Method != "remux" {
		t.Fatalf("B after A stopped = %+v", b.Decision)
	}
	// A again (with B's 15000 running it gets the 360p floor), then idle
	// beyond its timeout (not alive): its share is free too.
	a = e.playOK(ta, small, remoteAddr, nil)
	if b := e.playOK(tb, mid, remoteAddr, nil); b.Decision.Method != "video" {
		t.Fatalf("B with A running again = %+v", b.Decision)
	}
	e.player.mu.Lock()
	e.player.idle = map[string]bool{a.SessionID: true}
	e.player.mu.Unlock()
	if b := e.playOK(tb, mid, remoteAddr, nil); b.Decision.Method != "remux" {
		t.Fatalf("B after A went idle = %+v", b.Decision)
	}
}

func TestBandwidthHintLowersTheStep(t *testing.T) {
	e := remoteEnv(t, 100) // budget 80000
	tok := e.viewer("Friend", e.profile("Anna"))
	big, _ := e.movie("Big", probe4K40, "")
	// 0.8 × 3000 = 2400: 480p (1800 + 192).
	p := e.playOK(tok, big, remoteAddr, map[string]any{"bandwidthKbps": 3000})
	if p.Decision.Quality == nil || p.Decision.Quality.Height != 480 {
		t.Fatalf("hint 3000 = %+v %+v", p.Decision, p.Decision.Quality)
	}
	// Ignored (≤ 0) or clamped (no error): the 80000 budget, the source fits.
	for _, hint := range []int{0, -5, 5_000_000} {
		p := e.playOK(tok, big, remoteAddr, map[string]any{"bandwidthKbps": hint})
		if p.Decision.Method != "remux" || p.Decision.Quality != nil {
			t.Fatalf("hint %d = %+v", hint, p.Decision)
		}
	}
	// Not a number: the existing invalid_json.
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": big, "bandwidthKbps": "fast"}, withBearer(tok), withRemote(remoteAddr), withTLS)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_json")
}

// unlimited is the decision without a limit for a source on the test
// device (default capabilities, CPU).
func unlimited(t *testing.T, probeJSON string) play.Decision {
	return play.Decide(parseProbe(t, probeJSON), play.DefaultCapabilities(), play.Request{AudioIndex: -1, SubtitleIndex: -1}, nil)
}

func TestNoUploadNoHintIsUnlimited(t *testing.T) {
	e := remoteEnv(t, 0)
	tok := e.viewer("Friend", e.profile("Anna"))
	big, _ := e.movie("Big", probe4K40, "")
	p := e.playOK(tok, big, remoteAddr, nil)
	if c := e.player.lastCall(t); !reflect.DeepEqual(c.d, unlimited(t, probe4K40)) || c.d.Method != "remux" {
		t.Fatalf("Start decision = %+v", c.d)
	}
	if p.Decision.Quality != nil {
		t.Fatalf("quality = %+v", p.Decision.Quality)
	}
	st := decodeBody[watchingStatus](t, e.adminDo("GET", "/status", nil))
	if len(st.Watching) != 1 || !st.Watching[0].Remote || st.Watching[0].Quality != nil {
		t.Fatalf("watching = %+v", st.Watching)
	}
}

func TestNoUploadHintStillLimits(t *testing.T) {
	e := remoteEnv(t, 0)
	tok := e.viewer("Friend", e.profile("Anna"))
	big, _ := e.movie("Big", probe4K40, "")
	p := e.playOK(tok, big, remoteAddr, map[string]any{"bandwidthKbps": 3000})
	if p.Decision.Quality == nil || p.Decision.Quality.Height != 480 {
		t.Fatalf("decision = %+v %+v", p.Decision, p.Decision.Quality)
	}
}

func TestLocalPlayIgnoresUploadAndBandwidth(t *testing.T) {
	e := remoteEnv(t, 1) // budget 800, below every step
	tok := e.viewer("Living room", e.profile("Anna"))
	for i, src := range []string{probe4K40, probeMPEG2} {
		item, _ := e.movie("Film "+itoa(int64(i)), src, "")
		p := e.playOK(tok, item, "192.168.1.50:40000", map[string]any{"bandwidthKbps": 500})
		if c := e.player.lastCall(t); !reflect.DeepEqual(c.d, unlimited(t, src)) {
			t.Fatalf("Start decision = %+v", c.d)
		}
		if p.Decision.Quality != nil {
			t.Fatalf("quality = %+v", p.Decision.Quality)
		}
	}
}

func TestRemoteKeepsATranscodeForHome(t *testing.T) {
	for _, upload := range []int{20, 0} {
		e := remoteEnv(t, upload) // MaxTranscodes 2 (default): one remote transcode
		prof := e.profile("Anna")
		ta, tb, home := e.viewer("TV A", prof), e.viewer("TV B", prof), e.viewer("Home", prof)
		item, _ := e.movie("Old", probeMPEG2, "")
		fits, _ := e.movie("Fits", probeH264, "")
		if p := e.playOK(ta, item, remoteAddr, nil); p.Decision.Method != "video" {
			t.Fatalf("upload %d: A = %+v", upload, p.Decision)
		}
		starts := e.player.startCount()
		w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(tb), withRemote(remoteAddr), withTLS)
		wantStatus(t, w, http.StatusServiceUnavailable)
		wantError(t, w, "transcoder_busy")
		if e.player.startCount() != starts {
			t.Fatalf("upload %d: Start called for the refused transcode", upload)
		}
		// B may still copy; a local device still transcodes.
		e.playOK(tb, fits, remoteAddr, nil)
		if p := e.playOK(home, item, "192.168.1.50:40000", nil); p.Decision.Method != "video" {
			t.Fatalf("upload %d: home = %+v", upload, p.Decision)
		}
		// A replacing its own transcode is not refused.
		e.playOK(ta, item, remoteAddr, nil)
	}
}

func TestRemoteMayUseTheOnlySlot(t *testing.T) {
	e := remoteEnv(t, 20)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"maxTranscodes": 1}), http.StatusOK)
	prof := e.profile("Anna")
	ta, tb := e.viewer("TV A", prof), e.viewer("TV B", prof)
	item, _ := e.movie("Old", probeMPEG2, "")
	if p := e.playOK(ta, item, remoteAddr, nil); p.Decision.Method != "video" {
		t.Fatalf("A = %+v", p.Decision)
	}
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(tb), withRemote(remoteAddr), withTLS)
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantError(t, w, "transcoder_busy")
}

type watchingStatus struct {
	Watching []struct {
		DeviceName string `json:"deviceName"`
		Remote     bool   `json:"remote"`
		Quality    *struct {
			Height int `json:"height"`
			Kbps   int `json:"kbps"`
		} `json:"quality"`
	} `json:"watching"`
}

func TestWatchingShowsRemoteQuality(t *testing.T) {
	e := remoteEnv(t, 10)
	prof := e.profile("Anna")
	friend, home := e.viewer("Friend", prof), e.viewer("Home", prof)
	big, _ := e.movie("Big", probe4K40, "")
	e.playOK(friend, big, remoteAddr, nil)
	e.clock.add(time.Second) // a stable order
	e.playOK(home, big, "192.168.1.50:40000", nil)
	st := decodeBody[watchingStatus](t, e.adminDo("GET", "/status", nil))
	if len(st.Watching) != 2 {
		t.Fatalf("watching = %+v", st.Watching)
	}
	r, l := st.Watching[0], st.Watching[1]
	if r.DeviceName != "Friend" || !r.Remote || r.Quality == nil || r.Quality.Height != 720 || r.Quality.Kbps != 4192 {
		t.Fatalf("remote row = %+v %+v", r, r.Quality)
	}
	if l.DeviceName != "Home" || l.Remote || l.Quality != nil {
		t.Fatalf("local row = %+v", l)
	}
	// The raw JSON has quality null for the local row.
	w := e.adminDo("GET", "/status", nil)
	raw := decodeBody[map[string]any](t, w)
	rows := raw["watching"].([]any)
	if q, ok := rows[1].(map[string]any)["quality"]; !ok || q != nil {
		t.Fatalf("local quality = %v (present %v)", q, ok)
	}
}

// M4: a remote transcode whose ffmpeg finished (alive, still being watched)
// no longer holds a transcode slot, as in the player's own count; its share
// of the upload stays.
func TestFinishedRemoteTranscodeFreesSlot(t *testing.T) {
	for _, upload := range []int{20, 0} {
		e := remoteEnv(t, upload) // MaxTranscodes 2 (default): one remote transcode
		prof := e.profile("Anna")
		ta, tb := e.viewer("TV A", prof), e.viewer("TV B", prof)
		item, _ := e.movie("Old", probeMPEG2, "")
		pa := e.playOK(ta, item, remoteAddr, nil)
		if pa.Decision.Method != "video" {
			t.Fatalf("upload %d: A = %+v", upload, pa.Decision)
		}
		e.player.mu.Lock()
		e.player.finished = map[string]bool{pa.SessionID: true}
		e.player.mu.Unlock()
		if p := e.playOK(tb, item, remoteAddr, nil); p.Decision.Method != "video" {
			t.Fatalf("upload %d: B = %+v", upload, p.Decision)
		}
	}
}
