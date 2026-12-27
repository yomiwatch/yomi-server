package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/trailerrelay"
)

// fakeTrailers are YouTube trailers without YouTube: keys per TMDB id, and
// a stream for every key but "broken".
type fakeTrailers struct {
	keys    map[int64]string
	lookups int
	streams int
}

func (f *fakeTrailers) config(upstream string) *Trailers {
	return &Trailers{
		Key: func(_ context.Context, _ string, tmdbID int64) (string, error) {
			f.lookups++
			return f.keys[tmdbID], nil
		},
		HLS: func(_ context.Context, key string) (string, error) {
			f.streams++
			if key == "broken" {
				return "", errors.New("unplayable")
			}
			return upstream + "/" + key + "/master.m3u8", nil
		},
		Relay: &trailerrelay.Relay{Prefix: "/api/v1/trailers/relay/", Allow: func(*url.URL) bool { return true }},
	}
}

func newTrailerEnv(t *testing.T, f *fakeTrailers) *env {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1,CODECS=\"avc1.4d401f\",RESOLUTION=1280x720\nv.m3u8\n"))
	}))
	t.Cleanup(up.Close)
	return newEnv(t, func(c *Config) { c.Trailers = f.config(up.URL) })
}

func (e *env) setTMDB(item, tmdbID int64) {
	e.t.Helper()
	if _, err := e.db.Exec(`UPDATE items SET tmdb_id = ? WHERE id = ?`, tmdbID, item); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) trailerFile(item int64, probe string) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO trailers(item_id, path, probe_json) VALUES(?, ?, ?)`, item, "/media/movies/t"+itoa(item)+"-trailer.mkv", probe); err != nil {
		e.t.Fatal(err)
	}
}

func detailTrailerSource(t *testing.T, e *env, tok string, item int64) string {
	t.Helper()
	s, _ := detailTrailer(t, e, tok, item)
	return s
}

// detailTrailer is Detail.trailer's source and autoplay ("" without one).
func detailTrailer(t *testing.T, e *env, tok string, item int64) (string, bool) {
	t.Helper()
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(tok))
	wantStatus(t, w, 200)
	tr, _ := decodeBody[map[string]any](t, w)["trailer"].(map[string]any)
	s, _ := tr["source"].(string)
	a, _ := tr["autoplay"].(bool)
	return s, a
}

// "button": the trailer stays, but the title page may not start it by itself.
func TestTrailersOnlyWithTheButton(t *testing.T) {
	e := newEnv(t)
	_, tok, _ := e.tvSession()
	item, _ := e.movie("Local", probeH264, "")
	e.trailerFile(item, probeH264)
	if s, auto := detailTrailer(t, e, tok, item); s != "local" || !auto {
		t.Fatalf("auto: %q autoplay %v", s, auto)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"trailers": "button"}), 200)
	if s, auto := detailTrailer(t, e, tok, item); s != "local" || auto {
		t.Fatalf("button: %q autoplay %v", s, auto)
	}
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item)+"/trailer", nil, withBearer(tok))
	wantStatus(t, w, 200)
}

func TestTrailerSources(t *testing.T) {
	f := &fakeTrailers{keys: map[int64]string{11: "trailerKey1", 12: "", 13: "broken"}}
	e := newTrailerEnv(t, f)
	_, tok, _ := e.tvSession()
	local, _ := e.movie("Local", probeH264, "")
	e.trailerFile(local, probeH264)
	yt, _ := e.movie("YouTube", probeH264, "")
	e.setTMDB(yt, 11)
	none, _ := e.movie("None", probeH264, "")
	e.setTMDB(none, 12)
	broken, _ := e.movie("Broken", probeH264, "")
	e.setTMDB(broken, 13)
	unmatched, _ := e.movie("Unmatched", probeH264, "")

	for item, want := range map[int64]string{local: "local", yt: "youtube", none: "youtube", unmatched: ""} {
		if got := detailTrailerSource(t, e, tok, item); got != want {
			t.Errorf("item %d: detail trailer %q, want %q", item, got, want)
		}
	}

	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(local)+"/trailer", nil, withBearer(tok))
	wantStatus(t, w, 200)
	if b := decodeBody[map[string]string](t, w); b["source"] != "local" || b["playlistUrl"] != "" {
		t.Errorf("local: %v", b)
	}

	w = e.do(e.h, "GET", "/api/v1/items/"+itoa(yt)+"/trailer", nil, withBearer(tok))
	wantStatus(t, w, 200)
	b := decodeBody[map[string]string](t, w)
	if b["source"] != "youtube" || !strings.HasPrefix(b["playlistUrl"], "/api/v1/trailers/relay/") {
		t.Fatalf("youtube: %v", b)
	}
	// The relayed playlist is served without a token.
	m := e.do(e.h, "GET", b["playlistUrl"], nil)
	wantStatus(t, m, 200)
	if !strings.Contains(m.Body.String(), "/api/v1/trailers/relay/") {
		t.Errorf("master not rewritten:\n%s", m.Body)
	}
	// The key is looked up once.
	e.do(e.h, "GET", "/api/v1/items/"+itoa(yt)+"/trailer", nil, withBearer(tok))
	if f.lookups != 1 {
		t.Errorf("TMDB lookups %d, want 1", f.lookups)
	}

	for _, item := range []int64{none, broken, unmatched} {
		w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item)+"/trailer", nil, withBearer(tok))
		wantStatus(t, w, 404)
		wantError(t, w, apierr.CodeTrailerUnavailable)
	}
	// Known to have none: no longer promised on the title page.
	if got := detailTrailerSource(t, e, tok, none); got != "" {
		t.Errorf("no trailer at TMDB, detail still %q", got)
	}
}

// Trailers off: no trailer at all, neither from YouTube nor a file.
func TestTrailersOff(t *testing.T) {
	f := &fakeTrailers{keys: map[int64]string{11: "trailerKey1"}}
	e := newTrailerEnv(t, f)
	_, tok, _ := e.tvSession()
	yt, _ := e.movie("YouTube", probeH264, "")
	e.setTMDB(yt, 11)
	local, _ := e.movie("Local", probeH264, "")
	e.trailerFile(local, probeH264)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"trailers": "off"}), 200)
	for _, item := range []int64{yt, local} {
		if got := detailTrailerSource(t, e, tok, item); got != "" {
			t.Errorf("item %d: detail trailer %q with trailers off", item, got)
		}
		w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item)+"/trailer", nil, withBearer(tok))
		wantError(t, w, apierr.CodeTrailerUnavailable)
	}
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": local, "trailer": true}, withBearer(tok))
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeTrailerUnavailable)
	if f.lookups != 0 || f.streams != 0 {
		t.Errorf("asked TMDB %d and YouTube %d times while off", f.lookups, f.streams)
	}
}

// A trailer file plays through /play {trailer: true}: its own file, no
// subtitles, and a failure report is not counted for the device.
func TestPlayTrailerFile(t *testing.T) {
	e := newEnv(t)
	_, tok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "trailer": true}, withBearer(tok))
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeTrailerUnavailable)

	e.trailerFile(item, probeH264)
	w = e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "trailer": true}, withBearer(tok))
	wantStatus(t, w, 200)
	p := decodeBody[playResp](t, w)
	if len(p.Subtitles) != 0 {
		t.Errorf("trailer with subtitles: %+v", p.Subtitles)
	}
	f := e.do(e.h, "POST", "/api/v1/play/"+p.SessionID+"/failed", map[string]any{}, withBearer(tok))
	wantStatus(t, f, 409)
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM play_failures`).Scan(&n); err != nil || n != 0 {
		t.Errorf("failures stored %d, %v", n, err)
	}
}
