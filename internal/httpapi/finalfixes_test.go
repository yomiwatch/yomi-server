package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/play"
)

func withHardware(h hw.Hardware) func(*Config) { return func(c *Config) { c.Hardware = h } }

func playBody(item int64, sub int) map[string]any {
	return map[string]any{"itemId": item, "subtitleIndex": sub}
}

// C2: hardware with only H.264 never gets an HEVC transcode.
func TestPlayHEVCOnlyWithHEVCHardware(t *testing.T) {
	for _, tc := range []struct {
		hw   hw.Hardware
		want string
	}{
		{hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true}, "h264"},
		{hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true, HEVC: true}, "hevc"},
		{hw.Hardware{Kind: "cpu", H264: true, HEVC: true}, "h264"},
	} {
		e := newEnv(t, withHardware(tc.hw))
		_, sesTok, _ := e.tvSession()
		item, _ := e.movie("Alpha", probeH264, "")
		// Burning in PGS forces a video transcode.
		wantStatus(t, e.do(e.h, "POST", "/api/v1/play", playBody(item, 3), withBearer(sesTok)), 200)
		call := e.player.lastCall(t)
		if call.d.Method != "video" || call.d.VideoCodec != tc.want {
			t.Errorf("%+v: method %q codec %q, want video %q", tc.hw, call.d.Method, call.d.VideoCodec, tc.want)
		}
	}
}

// C1: full transcode folder → 507 with transcode_dir_full.
func TestPlayNoSpace(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.startErr = play.ErrNoSpace
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusInsufficientStorage)
	if f := wantError(t, w, "transcode_dir_full"); !strings.Contains(f, "not enough space in the transcode folder") {
		t.Fatalf("error = %q", f)
	}
}

func failureCounts(t *testing.T, e *env) map[string]int {
	t.Helper()
	rows, err := e.db.Query(`SELECT signature, count FROM play_failures`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	return out
}

// I2: if ffmpeg fails on the server, retry once right away with the next
// heavier step; if that works, the step is remembered.
func TestPlayServerFailureRetriesHeavier(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.readyErrs = []error{errors.New("ffmpeg: aac in fmp4 failed")}
	p := e.play(sesTok, item, 0)
	if n := e.player.startCount(); n != 2 {
		t.Fatalf("starts = %d, want 2", n)
	}
	first, second := e.player.calls[0].d, e.player.calls[1].d
	if first.Method != "remux" || second.Method != "audio" {
		t.Fatalf("methods = %q, %q", first.Method, second.Method)
	}
	if p.Decision.Method != "audio" || p.SessionID != "sessc" {
		t.Fatalf("response = %+v", p)
	}
	if len(e.player.stopped) != 1 || e.player.stopped[0] != "sessb" {
		t.Fatalf("stopped = %v", e.player.stopped)
	}
	// A failure on the server is certain: count 2 right away, so next time audio directly.
	if got := failureCounts(t, e); len(got) != 1 || got["audio-aac"] != 2 {
		t.Fatalf("failure signatures = %v", got)
	}
	e.play(sesTok, item, 0)
	if d := e.player.lastCall(t).d; d.Method != "audio" {
		t.Fatalf("next time method = %q", d.Method)
	}
}

// If the heavier step fails too, the file is to blame: 502 and nothing remembered.
func TestPlayServerFailureRetryAlsoFails(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.readyErr = errors.New("broken file")
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	if f := wantError(t, w, "ffmpeg_failed"); !strings.Contains(f, "playback could not be started") {
		t.Fatalf("error = %q", f)
	}
	if got := failureCounts(t, e); len(got) != 0 {
		t.Fatalf("failure signatures = %v, want none", got)
	}
}

// If there is no heavier step (video H.264 and audio already transcoded), no new attempt.
func TestPlayServerFailureNoHeavierStep(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	// No h264 and no aac: video becomes H.264 (cpu) and audio stereo aac.
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"vp9"}, "audio": []string{"opus"}}, withBearer(devTok)), 200)
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.readyErr = errors.New("encoder broken")
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	if n := e.player.startCount(); n != 1 {
		t.Fatalf("starts = %d, want 1", n)
	}
}

// I2: /failed without a signature (already the heaviest step) → 409.
func TestPlayFailedNoHeavierStep(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	w := e.do(e.h, "POST", "/api/v1/play", playBody(item, 3), withBearer(sesTok)) // burn-in → video h264
	wantStatus(t, w, 200)
	p := decodeBody[playResp](t, w)
	w = e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "video"}, withBearer(sesTok))
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "no_heavier_step")
}

// I1: keepalive and progress with sessionId keep the session alive.
func TestKeepaliveRefreshesSession(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)

	before := e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(sesTok)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before+1 {
		t.Fatal("keepalive did not touch the session")
	}
	// Another profile: not its session.
	other := e.selectProfile(devTok, e.profile("Bob"))
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(other)), http.StatusNotFound)

	// Progress with sessionId touches the session too.
	before = e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/progress/"+itoa(item),
		map[string]any{"positionS": 100, "durationS": 6000, "sessionId": p.SessionID}, withBearer(sesTok)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before+1 {
		t.Fatal("progress with sessionId did not touch the session")
	}
	// A foreign session with the progress is ignored (and touches nothing).
	before = e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/progress/"+itoa(item),
		map[string]any{"positionS": 100, "durationS": 6000, "sessionId": p.SessionID}, withBearer(other)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before {
		t.Fatal("progress of another profile touched the session")
	}

	// Already stopped at the player → 404.
	e.player.Stop(p.SessionID)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(sesTok)), http.StatusNotFound)
}

// I3: view and clear failures per device.
func TestAdminDeviceFailures(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "audio"}, withBearer(sesTok)), http.StatusNoContent)
	var devID int64
	if err := e.db.QueryRow(`SELECT id FROM devices WHERE kind = 'tv'`).Scan(&devID); err != nil {
		t.Fatal(err)
	}
	path := "/devices/" + itoa(devID) + "/failures"
	w := e.adminDo("GET", path, nil)
	wantStatus(t, w, 200)
	list := decodeBody[[]struct {
		Signature    string     `json:"signature"`
		Count        int        `json:"count"`
		LastFailedAt *time.Time `json:"lastFailedAt"`
	}](t, w)
	if len(list) != 1 || list[0].Signature != "audio-aac" || list[0].Count != 1 ||
		list[0].LastFailedAt == nil || !list[0].LastFailedAt.Equal(e.clock.now()) {
		t.Fatalf("failures = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", path, nil), http.StatusNoContent)
	w = e.adminDo("GET", path, nil)
	wantStatus(t, w, 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("after clearing = %s", w.Body)
	}
	wantStatus(t, e.adminDo("GET", "/devices/999/failures", nil), http.StatusNotFound)
	wantStatus(t, e.adminDo("DELETE", "/devices/999/failures", nil), http.StatusNotFound)
	// No access without the administrator's user cookie.
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1"+path, nil), http.StatusUnauthorized)
}

// I4: an aborted request does not abort the hardware test and stores no "cpu".
func TestHardwareRetestSurvivesCanceledRequest(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.RetestHardware = func(ctx context.Context) hw.Hardware {
			if ctx.Err() != nil {
				return hw.Hardware{Kind: "cpu"}
			}
			return hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.adminDo("POST", "/hardware/test", map[string]string{}, withContext(ctx))
	var saved string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'hardware'`).Scan(&saved)
	if !strings.Contains(saved, `"kind":"vaapi"`) {
		t.Fatalf("stored = %q", saved)
	}
	if e.api.currentHardware().Kind != "vaapi" {
		t.Fatalf("current hardware = %+v", e.api.currentHardware())
	}
}

func TestHardwareRetestTimeoutKeepsOld(t *testing.T) {
	old := hardwareRetestTimeout
	hardwareRetestTimeout = 20 * time.Millisecond
	t.Cleanup(func() { hardwareRetestTimeout = old })
	e := newEnv(t, func(c *Config) {
		c.RetestHardware = func(ctx context.Context) hw.Hardware {
			<-ctx.Done()
			return hw.Hardware{Kind: "cpu"}
		}
	})
	w := e.adminDo("POST", "/hardware/test", map[string]string{})
	wantStatus(t, w, http.StatusGatewayTimeout)
	wantError(t, w, "hardware_test_timeout")
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'hardware'`).Scan(&n)
	if n != 0 {
		t.Fatal("hardware stored after timeout")
	}
	if e.api.currentHardware().Kind != "cpu" || !e.api.currentHardware().H264 {
		t.Fatalf("current hardware changed: %+v", e.api.currentHardware())
	}
}

// M2: an empty video or audio list means the default for that part.
func TestCapabilitiesEmptyListsUseDefaults(t *testing.T) {
	e := newEnv(t)
	devTok, _, _ := e.tvSession()
	w := e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{}, "audio": []string{"aac"}, "hdr10": true}, withBearer(devTok))
	wantStatus(t, w, 200)
	got := decodeBody[capsJSON](t, w)
	def := play.DefaultCapabilities()
	if strings.Join(got.Video, ",") != strings.Join(def.Video, ",") || strings.Join(got.Audio, ",") != "aac" {
		t.Fatalf("caps = %+v", got)
	}
	w = e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"h264"}}, withBearer(devTok))
	wantStatus(t, w, 200)
	got = decodeBody[capsJSON](t, w)
	if strings.Join(got.Video, ",") != "h264" || strings.Join(got.Audio, ",") != strings.Join(def.Audio, ",") {
		t.Fatalf("caps = %+v", got)
	}
}

// A WaitReady timeout is not a definite ffmpeg failure: ffmpeg may just be
// slow (a cold disk, a busy CPU). No retry with a heavier step and nothing
// recorded; the app gets 502 stream_not_ready and may simply try again.
func TestPlayReadyTimeoutIsNotAFailure(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	e.player.readyErrs = []error{context.DeadlineExceeded}
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "stream_not_ready")
	if n := e.player.startCount(); n != 1 {
		t.Fatalf("starts = %d, want 1 (no retry after a timeout)", n)
	}
	if got := failureCounts(t, e); len(got) != 0 {
		t.Fatalf("failure signatures = %v, want none", got)
	}
	if len(e.player.stopped) != 1 {
		t.Fatalf("stopped = %v, want the timed-out session stopped", e.player.stopped)
	}
	// A wrapped deadline from a cancelled request context counts the same.
	e.player.readyErrs = []error{fmt.Errorf("wait: %w", context.Canceled)}
	w = e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "stream_not_ready")
	if n := e.player.startCount(); n != 2 {
		t.Fatalf("starts = %d, want 2", n)
	}
	if got := failureCounts(t, e); len(got) != 0 {
		t.Fatalf("failure signatures = %v, want none", got)
	}
}

// GET /devices carries each device's failure summary, so the Devices page
// needs no request per device: activeFailures counts the signatures that
// have reached the threshold (as "active" in /devices/{id}/failures) and
// lastFailedAt is the latest failure of any signature (null without one).
func TestAdminDevicesFailureSummary(t *testing.T) {
	e := newEnv(t)
	e.pair("Living room")
	e.pair("Bedroom")
	var first, second int64
	if err := e.db.QueryRow(`SELECT MIN(id), MAX(id) FROM devices WHERE kind = 'tv'`).Scan(&first, &second); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sig   string
		count int
		last  int64
	}{
		{"audio-aac", failureThreshold, 1_800_000_100},
		{"video-hevc", failureThreshold + 3, 1_800_000_300},
		{"subs-pgs", failureThreshold - 1, 1_800_000_500}, // not active, but the latest
	} {
		if _, err := e.db.Exec(`INSERT INTO play_failures(device_id, signature, count, last_failed) VALUES(?, ?, ?, ?)`,
			first, q.sig, q.count, q.last); err != nil {
			t.Fatal(err)
		}
	}
	type dev struct {
		ID             int64      `json:"id"`
		ActiveFailures *int       `json:"activeFailures"`
		LastFailedAt   *time.Time `json:"lastFailedAt"`
	}
	w := e.adminDo("GET", "/devices", nil)
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"lastFailedAt":null`) {
		t.Fatalf("lastFailedAt must be null for a device without failures: %s", w.Body)
	}
	ds := decodeBody[[]dev](t, w)
	if len(ds) != 2 {
		t.Fatalf("devices = %s", w.Body)
	}
	for _, d := range ds {
		if d.ActiveFailures == nil {
			t.Fatalf("device %d: no activeFailures in %s", d.ID, w.Body)
		}
		switch d.ID {
		case first:
			if *d.ActiveFailures != 2 || d.LastFailedAt == nil || !d.LastFailedAt.Equal(time.Unix(1_800_000_500, 0)) {
				t.Errorf("first device: %d, %v", *d.ActiveFailures, d.LastFailedAt)
			}
		case second:
			if *d.ActiveFailures != 0 || d.LastFailedAt != nil {
				t.Errorf("second device: %d, %v", *d.ActiveFailures, d.LastFailedAt)
			}
		}
	}
	// The per-device endpoint keeps working.
	list := decodeBody[[]map[string]any](t, e.adminDo("GET", "/devices/"+itoa(first)+"/failures", nil))
	if len(list) != 3 {
		t.Fatalf("per-device failures = %v", list)
	}
}
