package httpapi

import (
	"errors"
	"net/http"
	"testing"
)

func transcodeVideoOf(t *testing.T, e *env) bool {
	t.Helper()
	return decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)).TranscodeVideo
}

func TestTranscodeVideoSetting(t *testing.T) {
	e := newEnv(t)
	if !transcodeVideoOf(t, e) {
		t.Fatal("transcodeVideo must default to true")
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"transcodeVideo": false})
	wantStatus(t, w, http.StatusOK)
	if decodeBody[settingsJSON](t, w).TranscodeVideo {
		t.Fatal("PUT false: still true")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"hardwareMode": "cpu"}), http.StatusOK)
	if transcodeVideoOf(t, e) {
		t.Fatal("absent field changed transcodeVideo")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"transcodeVideo": true}), http.StatusOK)
	if !transcodeVideoOf(t, e) {
		t.Fatal("PUT true: still false")
	}
}

// transcodeOff switches video transcoding off.
func transcodeOff(t *testing.T, e *env) {
	t.Helper()
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"transcodeVideo": false}), http.StatusOK)
}

func TestTranscodeOffStillCopies(t *testing.T) {
	e := newEnv(t)
	transcodeOff(t, e)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	if p := e.play(sesTok, item, 0); p.Decision.Method != "remux" {
		t.Fatalf("method = %q, want remux", p.Decision.Method)
	}
	// Audio the TV cannot play is still transcoded, the video copied.
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"h264"}, "audio": []string{"opus"}}, withBearer(devTok)), 200)
	if p := e.play(sesTok, item, 0); p.Decision.Method != "audio" {
		t.Fatalf("method = %q, want audio", p.Decision.Method)
	}
}

func TestTranscodeOffRefusesVideo(t *testing.T) {
	e := newEnv(t)
	transcodeOff(t, e)
	_, sesTok, _ := e.tvSession()
	alpha, _ := e.movie("Alpha", probeH264, "")
	old, _ := e.movie("Old", probeMPEG2, "")
	for _, body := range []map[string]any{
		playBody(alpha, 3), // burned-in PGS subtitles
		{"itemId": old},    // a codec the TV cannot play
	} {
		w := e.do(e.h, "POST", "/api/v1/play", body, withBearer(sesTok))
		wantStatus(t, w, http.StatusConflict)
		wantError(t, w, "transcoding_off")
	}
	if n := e.player.startCount(); n != 0 {
		t.Fatalf("starts = %d, want 0", n)
	}
	// Switched on again, the same request transcodes.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"transcodeVideo": true}), http.StatusOK)
	if p := e.play(sesTok, old, 0); p.Decision.Method != "video" {
		t.Fatalf("method = %q, want video", p.Decision.Method)
	}
}

// A remote viewer whose limit needs a smaller video step is refused too,
// with transcoding_off (not transcoder_busy); a source that fits is copied.
func TestTranscodeOffRemote(t *testing.T) {
	e := remoteEnv(t, 10)
	transcodeOff(t, e)
	tok := e.viewer("Friend", e.profile("Anna"))
	big, _ := e.movie("Big", probe4K40, "")
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": big}, withBearer(tok), withRemote(remoteAddr), withTLS)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "transcoding_off")
	if n := e.player.startCount(); n != 0 {
		t.Fatalf("starts = %d, want 0", n)
	}
	fits, _ := e.movie("Fits", probe1080p6, "")
	if p := e.playOK(tok, fits, remoteAddr, nil); p.Decision.Method != "remux" || p.Decision.Quality != nil {
		t.Fatalf("decision = %+v", p.Decision)
	}
}

// A failed copy is not retried with a video transcode while it is off.
func TestTranscodeOffNoVideoRetry(t *testing.T) {
	for _, on := range []bool{true, false} {
		e := newEnv(t)
		if !on {
			transcodeOff(t, e)
		}
		devTok, sesTok, _ := e.tvSession()
		wantStatus(t, e.do(e.h, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"h264"}, "audio": []string{"opus"}}, withBearer(devTok)), 200)
		item, _ := e.movie("Alpha", probeH264, "")
		e.player.readyErrs = []error{errors.New("ffmpeg: copy failed")}
		w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
		if on {
			wantStatus(t, w, http.StatusOK)
			if n := e.player.startCount(); n != 2 || e.player.calls[0].d.Method != "audio" || e.player.calls[1].d.Method != "video" {
				t.Fatalf("on: starts = %d", n)
			}
			continue
		}
		wantStatus(t, w, http.StatusConflict)
		wantError(t, w, "transcoding_off")
		if n := e.player.startCount(); n != 1 {
			t.Fatalf("off: starts = %d, want 1", n)
		}
	}
}
