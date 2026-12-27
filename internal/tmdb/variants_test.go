package tmdb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/images"
)

// copyResizer "resizes" by copying, so tests can see which variants exist.
type copyResizer struct{}

func (copyResizer) Resize(_ context.Context, src, dst string, _ int, _ bool) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func (copyResizer) Available(context.Context) error { return nil }

func (e *menv) variants(key string) []string {
	e.t.Helper()
	m, _ := filepath.Glob(filepath.Join(e.store.Dir, key+".w*.webp"))
	var out []string
	for _, p := range m {
		out = append(out, filepath.Base(p)[len(key)+1:])
	}
	return out
}

// Matching only downloads; it tells the variant worker there is work.
func TestEnrichDownloadsOnlyAndNudges(t *testing.T) {
	e := newMenv(t)
	r := &countingResizer{}
	e.store.Resizer = r
	nudges := 0
	e.m.OnImages(func() { nudges++ })
	e.setInception()
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	it := e.item(id)
	if r.n != 0 || len(e.variants(it.poster)) != 0 {
		t.Fatalf("matching resized: %d calls, %v", r.n, e.variants(it.poster))
	}
	if nudges == 0 {
		t.Fatal("no nudge after downloading images")
	}
}

// countingResizer copies like copyResizer and counts; cancel (if set) runs
// after the given call.
type countingResizer struct {
	copyResizer
	n           int
	cancelAfter int
	cancel      func()
	unavailable bool
	avail       int // Available calls
}

func (c *countingResizer) Resize(ctx context.Context, src, dst string, w int, a bool) error {
	c.n++
	if c.cancel != nil && c.n == c.cancelAfter {
		c.cancel()
		return ctx.Err()
	}
	return c.copyResizer.Resize(ctx, src, dst, w, a)
}

func (c *countingResizer) Available(context.Context) error {
	c.avail++
	if c.unavailable {
		return errors.New("no libwebp")
	}
	return nil
}

// storedImage writes an original without variants and returns its key.
func (e *menv) storedImage(name, ext string) string {
	e.t.Helper()
	key := fmt.Sprintf("%032x", len(name)*7919+int(name[0]))
	os.MkdirAll(e.store.Dir, 0o755)
	if err := os.WriteFile(filepath.Join(e.store.Dir, key+ext), []byte(name), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return key
}

func (e *menv) setImages(id int64, poster, backdrop, logo, still string) {
	e.t.Helper()
	if _, err := e.db.Exec(`UPDATE items SET poster = ?, backdrop = ?, logo = ?, still = ? WHERE id = ?`,
		poster, backdrop, logo, still, id); err != nil {
		e.t.Fatal(err)
	}
}

func newWorker(e *menv) (*VariantWorker, *bytes.Buffer) {
	var buf bytes.Buffer
	w := NewVariantWorker(e.db, e.store, slog.New(slog.NewTextHandler(&buf, nil)))
	w.pause = 0
	return w, &buf
}

func TestVariantSweep(t *testing.T) {
	e := newMenv(t)
	r := &countingResizer{}
	e.store.Resizer = r
	poster, backdrop := e.storedImage("p", ".jpg"), e.storedImage("bb", ".jpg")
	logo, svg := e.storedImage("lll", ".png"), e.storedImage("ssss", ".svg")
	still := e.storedImage("ttttt", ".jpg")
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, poster, backdrop, logo, "")
	b := e.insert("movie", nil, "B", nil, nil, nil, "ok")
	e.setImages(b, "", "", svg, still)
	c := e.insert("movie", nil, "C", nil, nil, nil, "ok")
	e.setImages(c, "0123456789abcdef0123456789abcdef", "", "", "") // original gone
	e.insert("movie", nil, "D", nil, nil, nil, "ok")               // no images

	w, _ := newWorker(e)
	if n := w.Sweep(context.Background()); n != 4 {
		t.Fatalf("sweep made %d, want 4 images", n)
	}
	for _, c := range []struct{ key, want string }{
		{poster, "[w248.webp w500.webp]"}, {backdrop, "[w1920.webp w960.webp]"}, {logo, "[w300.webp w640.webp]"},
		{svg, "[]"}, {still, "[w960.webp]"},
	} {
		if got := fmt.Sprint(e.variants(c.key)); got != c.want {
			t.Errorf("variants of %s = %s, want %s", c.key, got, c.want)
		}
	}
	if r.n != 7 {
		t.Fatalf("resizes %d", r.n)
	}
	// Nothing missing: no work. A new image: only that one (a poster: two widths).
	if n := w.Sweep(context.Background()); n != 0 || r.n != 7 {
		t.Fatalf("second sweep made %d, resizes %d", n, r.n)
	}
	e.setImages(c, e.storedImage("new", ".jpg"), "", "", "")
	if n := w.Sweep(context.Background()); n != 1 || r.n != 9 {
		t.Fatalf("third sweep made %d, resizes %d", n, r.n)
	}
}

func TestVariantSweepWithoutWebPIsQuiet(t *testing.T) {
	e := newMenv(t)
	r := &countingResizer{unavailable: true}
	e.store.Resizer = r
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, e.storedImage("p", ".jpg"), "", "", "")
	w, log := newWorker(e)
	for range 3 {
		if n := w.Sweep(context.Background()); n != 0 || r.n != 0 {
			t.Fatalf("made %d, resizes %d", n, r.n)
		}
	}
	if n := strings.Count(log.String(), "no resized images"); n != 1 {
		t.Fatalf("logged %d times, want once: %s", n, log)
	}
	// Once ffmpeg has WebP, the next sweep does the work.
	r.unavailable = false
	if n := w.Sweep(context.Background()); n != 1 {
		t.Fatalf("made %d after WebP became available", n)
	}
}

func TestVariantSweepTriesFailedImagesOncePerStart(t *testing.T) {
	e := newMenv(t)
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, e.storedImage("p", ".jpg"), "", "", "")
	calls := 0
	e.store.Resizer = failingResizer{&calls}
	w, log := newWorker(e)
	w.Sweep(context.Background())
	w.Sweep(context.Background())
	// One attempt: both poster widths, once.
	if calls != 2 || !strings.Contains(log.String(), "resizing image failed") {
		t.Fatalf("calls %d, log %s", calls, log)
	}
	// A new start (a new worker) tries again.
	w2, _ := newWorker(e)
	w2.Sweep(context.Background())
	if calls != 4 {
		t.Fatalf("calls after restart %d", calls)
	}
}

type failingResizer struct{ n *int }

func (f failingResizer) Resize(context.Context, string, string, int, bool) error {
	*f.n++
	return errors.New("broken image")
}
func (failingResizer) Available(context.Context) error { return nil }

func TestVariantSweepStopsOnCancel(t *testing.T) {
	e := newMenv(t)
	ctx, cancel := context.WithCancel(context.Background())
	r := &countingResizer{cancelAfter: 3, cancel: cancel}
	e.store.Resizer = r
	for i := range 10 {
		id := e.insert("movie", nil, fmt.Sprint(i), nil, nil, nil, "ok")
		e.setImages(id, e.storedImage(strings.Repeat("x", i+1), ".jpg"), "", "", "")
	}
	w, _ := newWorker(e)
	w.Sweep(ctx)
	if r.n != 3 {
		t.Fatalf("resizes after cancel %d", r.n)
	}
	// Cancelled ones do not count as failed: the next sweep does them. Two
	// resizes per poster: the first was done, the second cancelled halfway.
	if n := w.Sweep(context.Background()); n != 9 {
		t.Fatalf("next sweep made %d, want 9", n)
	}
}

func TestVariantWorkerRunsAfterDelayAndOnNudge(t *testing.T) {
	e := newMenv(t)
	e.store.Resizer = &countingResizer{}
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	first := e.storedImage("p", ".jpg")
	e.setImages(a, first, "", "", "")
	w, _ := newWorker(e)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx, 10*time.Millisecond); close(done) }()
	waitFor(t, func() bool { return e.store.HasVariants(first, "poster") })

	second := e.storedImage("bb", ".jpg")
	e.setImages(a, first, second, "", "")
	w.Nudge()
	w.Nudge() // never blocks
	waitFor(t, func() bool { return e.store.HasVariants(second, "backdrop") })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTooLargeImageDoesNotFailTheItem(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.img.mu.Lock()
	e.img.big["/original/logo-nl.png"] = true
	e.img.mu.Unlock()
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	if r := e.enrich(false); r.Matched != 1 || r.Failed != 0 {
		t.Fatalf("result %+v", r)
	}
	it := e.item(id)
	if it.tmdbID.Int64 != 27205 || it.logo != "" || it.poster == "" {
		t.Fatalf("item %+v", it)
	}
}

func TestVariantSweepChecksWebPOnce(t *testing.T) {
	e := newMenv(t)
	r := &countingResizer{}
	e.store.Resizer = r
	w, _ := newWorker(e)
	for range 3 {
		w.Sweep(context.Background())
	}
	if r.avail != 1 {
		t.Fatalf("Available called %d times, want once per process", r.avail)
	}
}

// An image replaced while it was being resized is not a failure.
func TestVariantSweepIgnoresRemovedImages(t *testing.T) {
	e := newMenv(t)
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	key := e.storedImage("p", ".jpg")
	e.setImages(a, key, "", "", "")
	p, _ := e.store.Path(key)
	e.store.Resizer = removingResizer{p}
	w, log := newWorker(e)
	w.Sweep(context.Background())
	if strings.Contains(log.String(), "failed") || w.failed[key] {
		t.Fatalf("removed image logged as failure: %s", log)
	}
}

type removingResizer struct{ path string }

func (r removingResizer) Resize(_ context.Context, _, dst string, _ int, _ bool) error {
	os.Remove(r.path)
	return os.WriteFile(dst, []byte("webp"), 0o644)
}
func (removingResizer) Available(context.Context) error { return nil }

func TestNudgeOnlyWhenImagesFetched(t *testing.T) {
	e := newMenv(t)
	nudges := 0
	e.m.OnImages(func() { nudges++ })
	id := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	if err := e.m.save(context.Background(), id, meta{title: "A", tmdbID: 1, images: map[string]string{"poster": ""}}); err != nil {
		t.Fatal(err)
	}
	if nudges != 0 {
		t.Fatalf("nudged %d times without a download", nudges)
	}
	if err := e.m.save(context.Background(), id, meta{title: "A", tmdbID: 1,
		images: map[string]string{"poster": e.img.srv.URL + "/w780/p.jpg"}}); err != nil {
		t.Fatal(err)
	}
	if nudges != 1 {
		t.Fatalf("nudged %d times after a download", nudges)
	}
}

// Re-enriching the same title keeps an image that is now too large; a
// different title clears it.
func TestTooLargeImageKeepsExistingOnSameTitle(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	before := e.item(id).logo
	if before == "" {
		t.Fatal("no logo after the first match")
	}
	e.img.mu.Lock()
	e.img.big["/original/logo-nl.png"] = true
	e.img.mu.Unlock()
	if err := e.m.Assign(context.Background(), id, 27205); err != nil {
		t.Fatal(err)
	}
	if got := e.item(id).logo; got != before {
		t.Fatalf("logo = %q, want the existing %q", got, before)
	}
	if _, ok := e.store.Path(before); !ok {
		t.Fatal("existing logo removed")
	}
	// Another title: its logo is too large, the old one does not fit.
	e.fake.set("/movie/1", "nl-NL", map[string]any{"id": 1, "title": "Other", "overview": "Other.", "release_date": "2001-01-01",
		"poster_path": "/poster.jpg", "backdrop_path": "/backdrop.jpg"})
	e.setMovieRating(1, "12")
	e.fake.set("/movie/1/images", "", map[string]any{"logos": []map[string]any{{"file_path": "/logo-nl.png", "iso_639_1": "nl"}}})
	if err := e.m.Assign(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	if got := e.item(id).logo; got != "" {
		t.Fatalf("logo of another title kept: %q", got)
	}
}

// Collection posters and backdrops get their versions too.
func TestVariantSweepCollections(t *testing.T) {
	e := newMenv(t)
	e.store.Resizer = &countingResizer{}
	poster, backdrop := e.storedImage("cp", ".jpg"), e.storedImage("cbb", ".jpg")
	if _, err := e.db.Exec(`INSERT INTO collections(tmdb_id, name, poster, backdrop) VALUES(1, 'C', ?, ?)`, poster, backdrop); err != nil {
		t.Fatal(err)
	}
	w, _ := newWorker(e)
	if n := w.Sweep(context.Background()); n != 2 {
		t.Fatalf("sweep made %d, want 2 images", n)
	}
	if got := fmt.Sprint(e.variants(poster)); got != "[w248.webp w500.webp]" {
		t.Errorf("poster variants = %s", got)
	}
	if got := fmt.Sprint(e.variants(backdrop)); got != "[w1920.webp w960.webp]" {
		t.Errorf("backdrop variants = %s", got)
	}
}

// fakeFocuser gives every image the same focus, or fails.
type fakeFocuser struct {
	n      int
	fail   bool
	noFace bool
}

func (f *fakeFocuser) Focus(context.Context, string) (images.Focus, bool, error) {
	f.n++
	if f.fail {
		return images.Focus{}, false, errors.New("no picture")
	}
	if f.noFace {
		return images.Focus{}, false, nil
	}
	return images.Focus{X: 0.8, Y: 0.25}, true, nil
}

// focusOf reads the stored focus of key: row is false without a row, ok
// false for a row without a point.
func (e *menv) focusOf(key string) (f images.Focus, ok bool) {
	e.t.Helper()
	var x, y sql.NullFloat64
	if err := e.db.QueryRow(`SELECT x, y FROM image_focus WHERE key = ?`, key).Scan(&x, &y); err != nil {
		return f, false
	}
	return images.Focus{X: x.Float64, Y: y.Float64}, x.Valid
}

// A backdrop without a face is looked at once: stored without a point.
func TestVariantSweepFocusNoFace(t *testing.T) {
	e := newMenv(t)
	fo := &fakeFocuser{noFace: true}
	e.store.Focuser = fo
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	key := e.storedImage("bb", ".jpg")
	e.setImages(a, "", key, "", "")
	w, _ := newWorker(e)
	w.Sweep(context.Background())
	w.Sweep(context.Background())
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM image_focus WHERE key = ? AND x IS NULL`, key).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows without a point %d, %v", n, err)
	}
	if fo.n != 1 {
		t.Errorf("looked at %d times", fo.n)
	}
}

// Backdrops of items and collections get a focus once, also without
// WebP; one no item uses any more loses it.
func TestVariantSweepFocus(t *testing.T) {
	e := newMenv(t)
	fo := &fakeFocuser{}
	e.store.Resizer = &countingResizer{unavailable: true}
	e.store.Focuser = fo
	backdrop, cbackdrop := e.storedImage("bb", ".jpg"), e.storedImage("cbb", ".jpg")
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, e.storedImage("p", ".jpg"), backdrop, "", "")
	if _, err := e.db.Exec(`INSERT INTO collections(tmdb_id, name, poster, backdrop) VALUES(1, 'C', '', ?)`, cbackdrop); err != nil {
		t.Fatal(err)
	}
	w, _ := newWorker(e)
	if n := w.Sweep(context.Background()); n != 2 || fo.n != 2 {
		t.Fatalf("made %d, focus runs %d", n, fo.n)
	}
	for _, k := range []string{backdrop, cbackdrop} {
		if f, ok := e.focusOf(k); !ok || f != (images.Focus{X: 0.8, Y: 0.25}) {
			t.Errorf("focus of %s: %+v %v", k, f, ok)
		}
	}
	if n := w.Sweep(context.Background()); n != 0 || fo.n != 2 {
		t.Fatalf("second sweep made %d, focus runs %d", n, fo.n)
	}
	e.setImages(a, "", e.storedImage("new", ".jpg"), "", "")
	w.Sweep(context.Background())
	if _, ok := e.focusOf(backdrop); ok {
		t.Error("the focus of the replaced backdrop stayed")
	}
	if fo.n != 3 {
		t.Errorf("focus runs %d, want 3", fo.n)
	}
}

// A backdrop whose focus fails is tried once per start and logged.
func TestVariantSweepFocusFails(t *testing.T) {
	e := newMenv(t)
	fo := &fakeFocuser{fail: true}
	e.store.Focuser = fo
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, "", e.storedImage("bb", ".jpg"), "", "")
	w, log := newWorker(e)
	w.Sweep(context.Background())
	w.Sweep(context.Background())
	if fo.n != 1 || !strings.Contains(log.String(), "finding the focus of a backdrop failed") {
		t.Fatalf("focus runs %d, log %s", fo.n, log)
	}
}
