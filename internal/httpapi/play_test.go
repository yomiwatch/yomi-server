package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/flowan/yomi-server/internal/play"
)

type playResp struct {
	SessionID    string  `json:"sessionId"`
	PlaylistURL  string  `json:"playlistUrl"`
	StartSeconds float64 `json:"startSeconds"`
	DurationS    float64 `json:"durationS"`
	Decision     struct {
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

func (e *env) play(tok string, item int64, startS float64) playResp {
	e.t.Helper()
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": startS}, withBearer(tok))
	wantStatus(e.t, w, 200)
	return decodeBody[playResp](e.t, w)
}

func TestPlayReturnsPlaylistAndDecision(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.film("Alpha", probeH264, "")

	p := e.play(sesTok, item, 754.5)
	call := e.player.lastCall(t)
	if call.path != "/media/films/Alpha.mkv" || call.startS != 754.5 || call.d.Method != "ompakken" {
		t.Fatalf("Start-aanroep = %+v", call)
	}
	if p.SessionID == "" || p.PlaylistURL != "/api/v1/stream/"+sesTok+"/"+p.SessionID+"/index.m3u8" {
		t.Fatalf("playlistUrl = %q", p.PlaylistURL)
	}
	if p.Decision.Method != "ompakken" || p.Decision.VideoCodec != "copy" || p.StartSeconds != 754.5 || p.DurationS != 6000 {
		t.Fatalf("antwoord = %+v", p)
	}
	// Alleen tekstondertitels, met token in de query.
	if len(p.Subtitles) != 1 || p.Subtitles[0].Index != 2 ||
		p.Subtitles[0].URL != "/api/v1/subtitles/"+itoa(fileID)+"/2.vtt?t="+sesTok {
		t.Fatalf("ondertitels = %+v", p.Subtitles)
	}

	// Playlist en segment via de URL (geen Authorization-header).
	w := e.do(e.tv, "GET", p.PlaylistURL, nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "application/vnd.apple.mpegurl" || !strings.HasPrefix(w.Body.String(), "#EXTM3U") {
		t.Fatalf("playlist: %s %q", ct, w.Body)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("playlist zonder Allow-Origin")
	}
	seg := strings.TrimSuffix(p.PlaylistURL, "index.m3u8") + "seg0.m4s"
	w = e.do(e.tv, "GET", seg, nil)
	wantStatus(t, w, 200)
	if w.Body.String() != "segment" {
		t.Fatalf("segment = %q", w.Body)
	}
	wantStatus(t, e.do(e.tv, "GET", strings.TrimSuffix(p.PlaylistURL, "index.m3u8")+"..%2f..%2fetc", nil), http.StatusNotFound)
}

func TestPlayRefusesProblemFiles(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	broken, _ := e.film("Kapot", "", "ffprobe faalde")
	audioOnly, _ := e.film("Geluid", probeNoVideo, "")
	for _, item := range []int64{broken, audioOnly} {
		w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
		wantStatus(t, w, http.StatusConflict)
		wantFout(t, w)
	}
	if len(e.player.calls) != 0 {
		t.Fatal("player.Start aangeroepen voor een probleembestand")
	}
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": 999}, withBearer(sesTok)), http.StatusNotFound)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": broken, "startSeconds": -1}, withBearer(sesTok)), http.StatusBadRequest)
}

func TestPlayBusyAndNotReady(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.player.startErr = play.ErrBusy
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantFout(t, w)

	e.player.startErr = nil
	e.player.readyErr = errors.New("ffmpeg stopte")
	w = e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	wantFout(t, w)
	// Eén nieuwe poging met een zwaardere stap; beide sessies gestopt.
	if e.player.startCount() != 2 || len(e.player.stopped) != 2 {
		t.Fatalf("starts = %d, gestopt = %v", e.player.startCount(), e.player.stopped)
	}
}

func TestStreamNeedsOwnSessionToken(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	tail := "/" + p.SessionID + "/index.m3u8"

	// Apparaattoken in de URL: geen profiel → 401.
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/stream/"+devTok+tail, nil), http.StatusUnauthorized)
	// Ander profiel op hetzelfde apparaat → niet zijn sessie.
	other := e.selectProfile(devTok, e.profile("Bob", false))
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/stream/"+other+tail, nil), http.StatusNotFound)
	// Ander apparaat → niet zijn sessie.
	dev2 := e.pair("Slaapkamer")
	ses2 := e.selectProfile(dev2, e.profile("Cas", false))
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/stream/"+ses2+tail, nil), http.StatusNotFound)
	wantStatus(t, e.do(e.tv, "DELETE", "/api/v1/play/"+p.SessionID, nil, withBearer(ses2)), http.StatusNotFound)
	// Eigenaar wel.
	wantStatus(t, e.do(e.tv, "GET", p.PlaylistURL, nil), 200)
}

func TestStopPlay(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	wantStatus(t, e.do(e.tv, "DELETE", "/api/v1/play/"+p.SessionID, nil, withBearer(sesTok)), http.StatusNoContent)
	if len(e.player.stopped) != 1 || e.player.stopped[0] != p.SessionID {
		t.Fatalf("gestopt = %v", e.player.stopped)
	}
	wantStatus(t, e.do(e.tv, "GET", p.PlaylistURL, nil), http.StatusNotFound)
}

func TestPlayFailedRecordsSignature(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	fail := func(session string) {
		t.Helper()
		wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+session+"/failed", map[string]string{"stage": "video"}, withBearer(sesTok)), http.StatusNoContent)
	}
	count := func() int {
		t.Helper()
		var sig string
		var n int
		if err := e.db.QueryRow(`SELECT signature, count FROM play_failures`).Scan(&sig, &n); err != nil {
			t.Fatal(err)
		}
		if sig != "h264" {
			t.Fatalf("signatuur = %q", sig)
		}
		return n
	}
	p := e.play(sesTok, item, 0)
	fail(p.SessionID)
	fail(p.SessionID) // dezelfde sessie telt één keer
	if n := count(); n != 1 {
		t.Fatalf("count = %d, wil 1", n)
	}
	// Eén melding is nog geen bewijs: weer ompakken.
	p = e.play(sesTok, item, 0)
	if d := e.player.lastCall(t).d; d.Method != "ompakken" {
		t.Fatalf("na één melding methode = %q", d.Method)
	}
	fail(p.SessionID)
	if n := count(); n != 2 {
		t.Fatalf("count = %d, wil 2", n)
	}
	// Volgende poging: video omzetten.
	p = e.play(sesTok, item, 0) // stopt de vorige sessie
	if d := e.player.lastCall(t).d; d.Method != "video" {
		t.Fatalf("na twee meldingen methode = %q", d.Method)
	}
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "x"}, withBearer(sesTok)), http.StatusBadRequest)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/onbekend/failed", map[string]string{}, withBearer(sesTok)), http.StatusNotFound)
}

func TestSubtitlesNeedSessionToken(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, fileID := e.film("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)

	w := e.do(e.tv, "GET", p.Subtitles[0].URL, nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); ct != "text/vtt; charset=utf-8" || !strings.HasPrefix(w.Body.String(), "WEBVTT") {
		t.Fatalf("vtt: %s %q", ct, w.Body)
	}
	if len(e.subs) != 1 || e.subs[0] != 2 {
		t.Fatalf("omgezet spoor = %v", e.subs)
	}
	base := "/api/v1/subtitles/" + itoa(fileID)
	wantStatus(t, e.do(e.tv, "GET", base+"/2.vtt?t="+devTok, nil), http.StatusUnauthorized)
	wantStatus(t, e.do(e.tv, "GET", base+"/3.vtt?t="+sesTok, nil), http.StatusNotFound) // PGS
	wantStatus(t, e.do(e.tv, "GET", base+"/0.vtt?t="+sesTok, nil), http.StatusNotFound) // video
}
