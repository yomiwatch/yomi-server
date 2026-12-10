package httpapi

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func (e *env) addSub(fileID int64, kind, path, lang, status string, origin int64) int64 {
	e.t.Helper()
	var o any
	if origin != 0 {
		o = origin
	}
	r, err := e.db.Exec(`INSERT INTO subtitles(file_id, kind, path, language, status, origin_id, created_at) VALUES(?, ?, ?, ?, ?, ?, 1)`,
		fileID, kind, path, lang, status, o)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

type subCall struct {
	path  string
	index int
}

// recordSubCalls makes the fake converter note what it was asked to convert.
func (e *env) recordSubCalls() func() []subCall {
	var mu sync.Mutex
	var calls []subCall
	e.subMu.Lock()
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		mu.Lock()
		calls = append(calls, subCall{path, index})
		mu.Unlock()
		_, err := io.WriteString(w, "WEBVTT\n\n00:00.000 --> 00:01.000\nExternal\n")
		return err
	}
	e.subMu.Unlock()
	return func() []subCall { mu.Lock(); defer mu.Unlock(); return append([]subCall(nil), calls...) }
}

func TestExternalSubtitleListedAndConverted(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")
	id := e.addSub(fileID, "sidecar", "/media/movies/Alpha.en.srt", "en", "unchecked", 0)
	calls := e.recordSubCalls()
	idx := 1000 + int(id)

	// The detail page lists it as a normal text track.
	w := e.do(e.h, "GET", "/api/v1/items/"+itoa(item), nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"index":`+itoa(int64(idx))) || !strings.Contains(w.Body.String(), "Not checked") {
		t.Fatalf("detail = %s", w.Body)
	}

	p := e.play(sesTok, item, 0)
	var found bool
	for _, s := range p.Subtitles {
		if s.Index == idx {
			found = s.URL == p.subURL(idx) && s.Language == "eng"
		}
	}
	if !found {
		t.Fatalf("play subtitles = %+v", p.Subtitles)
	}
	w = e.do(e.h, "GET", p.subURL(idx), nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/vtt") || !strings.Contains(w.Body.String(), "External") {
		t.Fatalf("vtt: %s %q", ct, w.Body)
	}
	// The sidecar is the input file, its first stream.
	if c := calls(); len(c) != 1 || c[0] != (subCall{"/media/movies/Alpha.en.srt", 0}) {
		t.Fatalf("convert calls = %+v", c)
	}
	// Cached: a second request does not convert again.
	wantStatus(t, e.do(e.h, "GET", p.subURL(idx), nil), 200)
	if n := len(calls()); n != 1 {
		t.Fatalf("%d conversions, want 1", n)
	}
}

func TestPlayWithExternalSubtitleChosen(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")
	id := e.addSub(fileID, "download", "/media/movies/Alpha.nl.srt", "nl", "in_sync", 0)
	calls := e.recordSubCalls()
	idx := 1000 + int(id)
	w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "subtitleIndex": idx}, withBearer(sesTok))
	wantStatus(t, w, 200)
	p := decodeBody[struct {
		Decision struct {
			Subtitle      string `json:"subtitle"`
			SubtitleIndex int    `json:"subtitleIndex"`
			Warnings      []any  `json:"warnings"`
		} `json:"decision"`
	}](t, w)
	if p.Decision.Subtitle != "vtt" || p.Decision.SubtitleIndex != idx || len(p.Decision.Warnings) != 0 {
		t.Fatalf("decision = %+v", p.Decision)
	}
	// The conversion starts with /play, like for embedded tracks.
	eventually(t, "conversion after /play", func() bool { return len(calls()) == 1 })
}

func TestExternalSubtitleHiddenAndUnknown(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")
	rejected := e.addSub(fileID, "download", "/media/movies/Alpha.nl.srt", "nl", "rejected", 0)
	orig := e.addSub(fileID, "sidecar", "/media/movies/Alpha.fr.srt", "fr", "unchecked", 0)
	fixed := e.addSub(fileID, "corrected", "/cfg/Alpha.fr.srt", "fr", "corrected", orig)
	e.recordSubCalls()
	p := e.play(sesTok, item, 0)
	for _, s := range p.Subtitles {
		if s.Index == 1000+int(rejected) || s.Index == 1000+int(orig) {
			t.Fatalf("hidden track offered: %+v", p.Subtitles)
		}
	}
	if len(p.Subtitles) != 2 || p.Subtitles[1].Index != 1000+int(fixed) {
		t.Fatalf("subtitles = %+v", p.Subtitles)
	}
	wantStatus(t, e.do(e.h, "GET", p.subURL(1000+int(rejected)), nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", p.subURL(1000+int(orig)), nil), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", p.subURL(1999), nil), http.StatusNotFound)

	// Choosing one that is not offered: the existing warning, playing without subtitles.
	for _, idx := range []int{1000 + int(rejected), 1999} {
		w := e.do(e.h, "POST", "/api/v1/play", map[string]any{"itemId": item, "subtitleIndex": idx}, withBearer(sesTok))
		wantStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), "subtitle_track_missing") || strings.Contains(w.Body.String(), `"subtitle":"vtt"`) {
			t.Fatalf("index %d: %s", idx, w.Body)
		}
	}
}

func TestExternalSubtitleReconvertedWhenFileChanges(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	item, fileID := e.movie("Alpha", probeH264, "")
	path := filepath.Join(t.TempDir(), "Alpha.nl.srt")
	if err := os.WriteFile(path, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(path, old, old)
	id := e.addSub(fileID, "download", path, "nl", "in_sync", 0)
	calls := e.recordSubCalls()
	p := e.play(sesTok, item, 0)
	url := p.subURL(1000 + int(id))
	wantStatus(t, e.do(e.h, "GET", url, nil), 200)
	// Yomi replaces its own file: the cached conversion is stale.
	if err := os.WriteFile(path, []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(e.h, "GET", url, nil), 200)
	if n := len(calls()); n != 2 {
		t.Fatalf("%d conversions, want 2", n)
	}
}

func TestFFmpegConvertsExternalSRT(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "a.nl.srt")
	if err := os.WriteFile(path, []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := ffmpegSubtitles(ffmpeg)(t.Context(), path, 0, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "WEBVTT") || !strings.Contains(out.String(), "Hallo") {
		t.Fatalf("vtt = %q", out.String())
	}
}

// Every sidecar format converts with the demuxer named for its extension,
// and an SRT that looks like a playlist is still read as SRT.
func TestFFmpegConvertsEachSubtitleFormat(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"a.vtt":   "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHallo\n",
		"a.ass":   "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,Hallo\n",
		"a.ssa":   "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,Hallo\n",
		"m3u.srt": "#EXTM3U\n1\n00:00:01,000 --> 00:00:02,000\nHallo\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := ffmpegSubtitles(ffmpeg)(t.Context(), path, 0, &out); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !strings.HasPrefix(out.String(), "WEBVTT") || !strings.Contains(out.String(), "Hallo") {
			t.Errorf("%s: vtt = %q", name, out.String())
		}
	}
}

func TestFFmpegConvertsLatin1SRT(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a.nl.srt")
	if err := os.WriteFile(path, []byte("1\n00:00:01,000 --> 00:00:02,000\nCaf\xe9 \xeb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := ffmpegSubtitles(ffmpeg)(t.Context(), path, 0, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Café ë") {
		t.Fatalf("vtt = %q", out.String())
	}
	// A file without cues is a failure, not an empty track.
	empty := filepath.Join(dir, "empty.srt")
	os.WriteFile(empty, []byte("garbage\n"), 0o644)
	if err := ffmpegSubtitles(ffmpeg)(t.Context(), empty, 0, io.Discard); err == nil {
		t.Fatal("no error for a file without cues")
	}
}
