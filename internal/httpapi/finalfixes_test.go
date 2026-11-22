package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flowan/yomi-server/internal/hw"
	"github.com/flowan/yomi-server/internal/play"
)

func withHardware(h hw.Hardware) func(*Config) { return func(c *Config) { c.Hardware = h } }

func playBody(item int64, sub int) map[string]any {
	return map[string]any{"itemId": item, "subtitleIndex": sub}
}

// C2: hardware met alleen H.264 krijgt nooit een HEVC-omzetting.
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
		item, _ := e.film("Alpha", probeH264, "")
		// PGS inbranden dwingt video omzetten af.
		wantStatus(t, e.do(e.tv, "POST", "/api/v1/play", playBody(item, 3), withBearer(sesTok)), 200)
		call := e.player.lastCall(t)
		if call.d.Method != "video" || call.d.VideoCodec != tc.want {
			t.Errorf("%+v: methode %q codec %q, wil video %q", tc.hw, call.d.Method, call.d.VideoCodec, tc.want)
		}
	}
}

// C1: volle transcodemap → 507 met Nederlandse uitleg.
func TestPlayNoSpace(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.player.startErr = play.ErrNoSpace
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusInsufficientStorage)
	if f := wantFout(t, w); !strings.Contains(f, "te weinig ruimte in de transcodemap") {
		t.Fatalf("fout = %q", f)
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

// I2: faalt ffmpeg op de server, dan meteen één keer opnieuw met de
// volgende zwaardere stap; werkt die, dan wordt de stap onthouden.
func TestPlayServerFailureRetriesHeavier(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.player.readyErrs = []error{errors.New("ffmpeg: aac in fmp4 mislukt")}
	p := e.play(sesTok, item, 0)
	if n := e.player.startCount(); n != 2 {
		t.Fatalf("starts = %d, wil 2", n)
	}
	first, second := e.player.calls[0].d, e.player.calls[1].d
	if first.Method != "ompakken" || second.Method != "audio" {
		t.Fatalf("methodes = %q, %q", first.Method, second.Method)
	}
	if p.Decision.Method != "audio" || p.SessionID != "sessc" {
		t.Fatalf("antwoord = %+v", p)
	}
	if len(e.player.stopped) != 1 || e.player.stopped[0] != "sessb" {
		t.Fatalf("gestopt = %v", e.player.stopped)
	}
	// Op de server mislukt is zeker: meteen count 2, dus de volgende keer direct audio.
	if got := failureCounts(t, e); len(got) != 1 || got["audio-aac"] != 2 {
		t.Fatalf("faalsignaturen = %v", got)
	}
	e.play(sesTok, item, 0)
	if d := e.player.lastCall(t).d; d.Method != "audio" {
		t.Fatalf("volgende keer methode = %q", d.Method)
	}
}

// Faalt ook de zwaardere stap, dan ligt het aan het bestand: 502 en niets onthouden.
func TestPlayServerFailureRetryAlsoFails(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	e.player.readyErr = errors.New("kapot bestand")
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	if f := wantFout(t, w); !strings.Contains(f, "afspelen kon niet worden gestart") {
		t.Fatalf("fout = %q", f)
	}
	if got := failureCounts(t, e); len(got) != 0 {
		t.Fatalf("faalsignaturen = %v, wil geen", got)
	}
}

// Is er geen zwaardere stap (video H.264 en audio al omgezet), dan geen nieuwe poging.
func TestPlayServerFailureNoHeavierStep(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	// Geen h264 en geen aac: video wordt H.264 (cpu) en audio stereo aac.
	wantStatus(t, e.do(e.tv, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"vp9"}, "audio": []string{"opus"}}, withBearer(devTok)), 200)
	item, _ := e.film("Alpha", probeH264, "")
	e.player.readyErr = errors.New("encoder kapot")
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item}, withBearer(sesTok))
	wantStatus(t, w, http.StatusBadGateway)
	if n := e.player.startCount(); n != 1 {
		t.Fatalf("starts = %d, wil 1", n)
	}
}

// I2: /failed zonder signatuur (al de zwaarste stap) → 409.
func TestPlayFailedNoHeavierStep(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	w := e.do(e.tv, "POST", "/api/v1/play", playBody(item, 3), withBearer(sesTok)) // inbranden → video h264
	wantStatus(t, w, 200)
	p := decodeBody[playResp](t, w)
	w = e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "video"}, withBearer(sesTok))
	wantStatus(t, w, http.StatusConflict)
	if f := wantFout(t, w); f != "geen zwaardere afspeelstap beschikbaar" {
		t.Fatalf("fout = %q", f)
	}
}

// I1: keepalive en voortgang met sessionId houden de sessie in leven.
func TestKeepaliveRefreshesSession(t *testing.T) {
	e := newEnv(t)
	devTok, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)

	before := e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(sesTok)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before+1 {
		t.Fatal("keepalive heeft de sessie niet aangeraakt")
	}
	// Ander profiel: niet zijn sessie.
	other := e.selectProfile(devTok, e.profile("Bob", false))
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(other)), http.StatusNotFound)

	// Voortgang met sessionId raakt de sessie ook aan.
	before = e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.tv, "PUT", "/api/v1/progress/"+itoa(item),
		map[string]any{"positionS": 100, "durationS": 6000, "sessionId": p.SessionID}, withBearer(sesTok)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before+1 {
		t.Fatal("voortgang met sessionId heeft de sessie niet aangeraakt")
	}
	// Een vreemde sessie bij de voortgang wordt genegeerd (en raakt niets aan).
	before = e.player.getCount(p.SessionID)
	wantStatus(t, e.do(e.tv, "PUT", "/api/v1/progress/"+itoa(item),
		map[string]any{"positionS": 100, "durationS": 6000, "sessionId": p.SessionID}, withBearer(other)), http.StatusNoContent)
	if e.player.getCount(p.SessionID) != before {
		t.Fatal("voortgang van een ander profiel raakte de sessie aan")
	}

	// Al gestopt bij de speler → 404.
	e.player.Stop(p.SessionID)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/keepalive", nil, withBearer(sesTok)), http.StatusNotFound)
}

// I3: storingen per apparaat bekijken en wissen.
func TestAdminDeviceFailures(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, _ := e.film("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]string{"stage": "audio"}, withBearer(sesTok)), http.StatusNoContent)
	var devID int64
	if err := e.db.QueryRow(`SELECT id FROM devices`).Scan(&devID); err != nil {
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
		t.Fatalf("storingen = %s", w.Body)
	}
	wantStatus(t, e.adminDo("DELETE", path, nil), http.StatusNoContent)
	w = e.adminDo("GET", path, nil)
	wantStatus(t, w, 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("na wissen = %s", w.Body)
	}
	wantStatus(t, e.adminDo("GET", "/devices/999/failures", nil), http.StatusNotFound)
	wantStatus(t, e.adminDo("DELETE", "/devices/999/failures", nil), http.StatusNotFound)
	// Zonder beheercookie geen toegang.
	wantStatus(t, e.do(e.admin, "GET", "/admin/api/v1"+path, nil), http.StatusUnauthorized)
}

// I4: een afgebroken verzoek breekt de hardwaretest niet af en slaat geen "cpu" op.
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
		t.Fatalf("opgeslagen = %q", saved)
	}
	if e.api.currentHardware().Kind != "vaapi" {
		t.Fatalf("actuele hardware = %+v", e.api.currentHardware())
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
	wantFout(t, w)
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'hardware'`).Scan(&n)
	if n != 0 {
		t.Fatal("hardware opgeslagen na time-out")
	}
	if e.api.currentHardware().Kind != "cpu" || !e.api.currentHardware().H264 {
		t.Fatalf("actuele hardware gewijzigd: %+v", e.api.currentHardware())
	}
}

// M2: een lege video- of audiolijst betekent de standaard voor dat deel.
func TestCapabilitiesEmptyListsUseDefaults(t *testing.T) {
	e := newEnv(t)
	devTok, _, _ := e.tvSession()
	w := e.do(e.tv, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{}, "audio": []string{"aac"}, "hdr10": true}, withBearer(devTok))
	wantStatus(t, w, 200)
	got := decodeBody[capsJSON](t, w)
	def := play.DefaultCapabilities()
	if strings.Join(got.Video, ",") != strings.Join(def.Video, ",") || strings.Join(got.Audio, ",") != "aac" {
		t.Fatalf("caps = %+v", got)
	}
	w = e.do(e.tv, "PUT", "/api/v1/capabilities", map[string]any{"video": []string{"h264"}}, withBearer(devTok))
	wantStatus(t, w, 200)
	got = decodeBody[capsJSON](t, w)
	if strings.Join(got.Video, ",") != "h264" || strings.Join(got.Audio, ",") != strings.Join(def.Audio, ",") {
		t.Fatalf("caps = %+v", got)
	}
}
