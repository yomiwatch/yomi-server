package stills

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/play"
)

type call struct {
	video     string
	at        float64
	prefilter string
}

// fakeGrabber writes the video's path as the frame and records the calls;
// fail returns an error for a call instead.
type fakeGrabber struct {
	calls []call
	fail  func(c call) error
}

func (g *fakeGrabber) Frame(_ context.Context, video string, at float64, prefilter, dst string) error {
	c := call{video, at, prefilter}
	g.calls = append(g.calls, c)
	if g.fail != nil {
		if err := g.fail(c); err != nil {
			return err
		}
	}
	return os.WriteFile(dst, []byte(video), 0o644)
}

type env struct {
	t     *testing.T
	db    *sql.DB
	store *images.Store
	grab  *fakeGrabber
	tmdb  bool
	made  int // onCreated calls
	w     *Worker
	lib   int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	res, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('series', '/media/series')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := res.LastInsertId()
	e := &env{t: t, db: d, store: images.New(t.TempDir()), grab: &fakeGrabber{}, tmdb: true, lib: lib}
	e.w = New(d, e.store, e.grab, func() bool { return e.tmdb }, func() { e.made++ }, slog.New(slog.DiscardHandler))
	e.w.pause = 0
	return e
}

func (e *env) item(kind string, parent any, season, episode any, tmdbID any, status string) int64 {
	e.t.Helper()
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, season, episode, tmdb_id, status)
		VALUES(?, ?, ?, 'x', ?, ?, ?, ?)`, kind, parent, e.lib, season, episode, tmdbID, status)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (e *env) file(item int64, path, probeJSON, problem string) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO files(item_id, path, probe_json, problem) VALUES(?, ?, ?, ?)`,
		item, path, probeJSON, problem); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) still(id int64) (key, src string) {
	e.t.Helper()
	if err := e.db.QueryRow(`SELECT still, still_src FROM items WHERE id = ?`, id).Scan(&key, &src); err != nil {
		e.t.Fatal(err)
	}
	return key, src
}

const probe600 = `{"format": {"duration": "600.0"}, "streams": [{"codec_type": "video", "codec_name": "h264", "width": 1920, "height": 1080}]}`
const probeHDR = `{"format": {"duration": "1000.0"}, "streams": [{"codec_type": "video", "codec_name": "hevc", "width": 3840, "height": 2160, "color_transfer": "smpte2084", "pix_fmt": "yuv420p10le"}]}`

// A matched series: only episodes TMDB is done with get a still, from 20%
// into their first file without a problem.
func TestSweepWaitsForTMDB(t *testing.T) {
	e := newEnv(t)
	series := e.item("series", nil, nil, nil, 1399, "ok")
	season := e.item("season", series, 1, nil, 3624, "ok")
	matched := e.item("episode", season, 1, 1, 63056, "ok") // TMDB had no still
	e.file(matched, "/media/series/broken.mkv", probe600, "unreadable")
	e.file(matched, "/media/series/e1.mkv", probe600, "")
	pending := e.item("episode", season, 1, 2, nil, "ok") // not filled in yet
	e.file(pending, "/media/series/e2.mkv", probe600, "")
	unrecognized := e.item("episode", season, 1, 3, nil, "unrecognized")
	e.file(unrecognized, "/media/series/e3.mkv", probe600, "")
	hasStill := e.item("episode", season, 1, 4, 63058, "ok")
	e.file(hasStill, "/media/series/e4.mkv", probe600, "")
	if _, err := e.db.Exec(`UPDATE items SET still = 'abc', still_src = 'https://tmdb/s.jpg' WHERE id = ?`, hasStill); err != nil {
		t.Fatal(err)
	}
	noFile := e.item("episode", season, 1, 5, 63059, "ok")

	if n := e.w.Sweep(context.Background()); n != 2 {
		t.Fatalf("made %d, want 2 (calls %+v)", n, e.grab.calls)
	}
	want := []call{{"/media/series/e1.mkv", 120, ""}, {"/media/series/e3.mkv", 120, ""}}
	if len(e.grab.calls) != 2 || e.grab.calls[0] != want[0] || e.grab.calls[1] != want[1] {
		t.Fatalf("calls %+v, want %+v", e.grab.calls, want)
	}
	for _, id := range []int64{matched, unrecognized} {
		key, src := e.still(id)
		p, ok := e.store.Path(key)
		if !ok || src != Source || filepath.Ext(p) != ".jpg" {
			t.Fatalf("episode %d: still %q (%v), src %q", id, key, ok, src)
		}
	}
	for _, id := range []int64{pending, noFile} {
		if key, _ := e.still(id); key != "" {
			t.Fatalf("episode %d got a still", id)
		}
	}
	if key, _ := e.still(hasStill); key != "abc" {
		t.Fatal("TMDB still replaced")
	}
	if e.made != 1 {
		t.Fatalf("onCreated called %d times", e.made)
	}

	// A second sweep has nothing to do.
	if n := e.w.Sweep(context.Background()); n != 0 || len(e.grab.calls) != 2 || e.made != 1 {
		t.Fatalf("second sweep made %d, calls %d, onCreated %d", n, len(e.grab.calls), e.made)
	}
}

// Without TMDB nothing waits; an unrecognised series counts as done too.
func TestSweepWithoutMatching(t *testing.T) {
	e := newEnv(t)
	series := e.item("series", nil, nil, nil, nil, "ok")
	season := e.item("season", series, 1, nil, nil, "ok")
	ep := e.item("episode", season, 1, 1, nil, "ok")
	e.file(ep, "/media/series/e1.mkv", probe600, "")
	if n := e.w.Sweep(context.Background()); n != 0 {
		t.Fatal("did not wait for TMDB")
	}
	e.tmdb = false
	if n := e.w.Sweep(context.Background()); n != 1 {
		t.Fatalf("without TMDB made %d", n)
	}

	e.tmdb = true
	other := e.item("series", nil, nil, nil, nil, "unrecognized")
	oseason := e.item("season", other, 1, nil, nil, "ok")
	ep2 := e.item("episode", oseason, 1, 1, nil, "ok")
	e.file(ep2, "/media/series/o1.mkv", probe600, "")
	if n := e.w.Sweep(context.Background()); n != 1 {
		t.Fatalf("unrecognised series: made %d", n)
	}
}

// HDR is tone mapped; without zscale it is grabbed without. A position past
// the last keyframe falls back to the start. A failure is not retried.
func TestSweepFallbacks(t *testing.T) {
	e := newEnv(t)
	e.tmdb = false
	hdr := e.item("episode", nil, 1, 1, nil, "ok")
	e.file(hdr, "/media/series/hdr.mkv", probeHDR, "")
	short := e.item("episode", nil, 1, 2, nil, "ok")
	e.file(short, "/media/series/short.mkv", probe600, "")
	broken := e.item("episode", nil, 1, 3, nil, "ok")
	e.file(broken, "/media/series/broken.mkv", probe600, "")
	e.grab.fail = func(c call) error {
		switch {
		case c.video == "/media/series/hdr.mkv" && c.prefilter != "":
			return errors.New("No such filter: 'zscale'")
		case c.video == "/media/series/short.mkv" && c.at > 0:
			return images.ErrNoFrame
		case c.video == "/media/series/broken.mkv":
			return errors.New("invalid data")
		}
		return nil
	}
	if n := e.w.Sweep(context.Background()); n != 2 {
		t.Fatalf("made %d", n)
	}
	want := []call{
		{"/media/series/hdr.mkv", 200, play.TonemapCPUChain}, {"/media/series/hdr.mkv", 200, ""},
		{"/media/series/short.mkv", 120, ""}, {"/media/series/short.mkv", 0, ""},
		{"/media/series/broken.mkv", 120, ""},
	}
	if len(e.grab.calls) != len(want) {
		t.Fatalf("calls %+v", e.grab.calls)
	}
	for i := range want {
		if e.grab.calls[i] != want[i] {
			t.Fatalf("call %d: %+v, want %+v", i, e.grab.calls[i], want[i])
		}
	}
	if key, _ := e.still(broken); key != "" {
		t.Fatal("broken episode got a still")
	}
	if n := e.w.Sweep(context.Background()); n != 0 || len(e.grab.calls) != len(want) {
		t.Fatal("failed episode tried again")
	}
	tmps, _ := filepath.Glob(filepath.Join(e.store.Dir, ".tmp-*"))
	if len(tmps) != 0 {
		t.Fatalf("temporary files left: %v", tmps)
	}
}

// An episode that got a still meanwhile keeps it; the frame is removed.
func TestSweepLosesRace(t *testing.T) {
	e := newEnv(t)
	e.tmdb = false
	ep := e.item("episode", nil, 1, 1, nil, "ok")
	e.file(ep, "/media/series/e1.mkv", probe600, "")
	e.grab.fail = func(call) error {
		_, err := e.db.Exec(`UPDATE items SET still = 'tmdbkey' WHERE id = ?`, ep)
		return err
	}
	if n := e.w.Sweep(context.Background()); n != 0 {
		t.Fatalf("made %d", n)
	}
	if key, _ := e.still(ep); key != "tmdbkey" {
		t.Fatalf("still %q", key)
	}
	if m, _ := filepath.Glob(filepath.Join(e.store.Dir, "*.jpg")); len(m) != 0 {
		t.Fatalf("frame left: %v", m)
	}
}

// The real ffmpeg: a frame from 20% in, and ErrNoFrame past the end.
func TestFFmpegFrame(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	video := filepath.Join(dir, "v.mkv")
	if out, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-f", "lavfi",
		"-i", "testsrc2=size=2560x1440:rate=25:duration=30", "-c:v", "libx264", "-g", "50", "-pix_fmt", "yuv420p", video).CombinedOutput(); err != nil {
		t.Skipf("cannot make a test video: %v: %s", err, out)
	}
	store := images.New(filepath.Join(dir, "images"))
	g := images.FFmpeg{Path: ff}
	key, err := store.Create(".jpg", func(dst string) error { return g.Frame(context.Background(), video, 6, "", dst) })
	if err != nil {
		t.Fatal(err)
	}
	p, _ := store.Path(key)
	fp, _ := exec.LookPath("ffprobe")
	if fp != "" {
		out, err := exec.Command(fp, "-v", "error", "-show_entries", "stream=codec_name,width", "-of", "csv=p=0", p).Output()
		if err != nil || string(out) != "mjpeg,1920\n" {
			t.Fatalf("frame: %q %v", out, err)
		}
	}
	_, err = store.Create(".jpg", func(dst string) error { return g.Frame(context.Background(), video, 60, "", dst) })
	if !errors.Is(err, images.ErrNoFrame) {
		t.Fatalf("past the end: %v", err)
	}
}
