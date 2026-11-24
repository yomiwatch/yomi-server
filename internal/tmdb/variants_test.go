package tmdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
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

func TestEnrichMakesVariantsPerKind(t *testing.T) {
	e := newMenv(t)
	e.store.Resizer = copyResizer{}
	e.setInception()
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	it := e.item(id)
	for _, c := range []struct {
		key  string
		want string
	}{
		{it.poster, "[w248.webp]"},
		{it.backdrop, "[w1920.webp w960.webp]"},
		{it.logo, "[w300.webp w640.webp]"},
	} {
		if got := fmt.Sprint(e.variants(c.key)); got != c.want {
			t.Errorf("variants of %s = %s, want %s", c.key, got, c.want)
		}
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

func (e *menv) backfillSetting() string {
	var v string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'image_variants_backfill'`).Scan(&v)
	return v
}

func TestBackfillImageVariants(t *testing.T) {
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

	n, err := e.m.BackfillImageVariants(context.Background())
	if err != nil || n != 4 {
		t.Fatalf("backfill = %d, %v; want 4 images", n, err)
	}
	for _, c := range []struct{ key, want string }{
		{poster, "[w248.webp]"}, {backdrop, "[w1920.webp w960.webp]"}, {logo, "[w300.webp w640.webp]"},
		{svg, "[]"}, {still, "[w960.webp]"},
	} {
		if got := fmt.Sprint(e.variants(c.key)); got != c.want {
			t.Errorf("variants of %s = %s, want %s", c.key, got, c.want)
		}
	}
	if r.n != 6 || e.backfillSetting() != "done" {
		t.Fatalf("resizes %d, setting %q", r.n, e.backfillSetting())
	}
	// Done once: a second run does nothing, not even for new images.
	e.setImages(c, e.storedImage("new", ".jpg"), "", "", "")
	if n, err := e.m.BackfillImageVariants(context.Background()); n != 0 || err != nil || r.n != 6 {
		t.Fatalf("second run = %d, %v, resizes %d", n, err, r.n)
	}
}

func TestBackfillImageVariantsWaitsForWebP(t *testing.T) {
	e := newMenv(t)
	e.store.Resizer = &countingResizer{unavailable: true}
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	e.setImages(a, e.storedImage("p", ".jpg"), "", "", "")
	if _, err := e.m.BackfillImageVariants(context.Background()); err == nil {
		t.Fatal("no error without WebP")
	}
	if e.backfillSetting() == "done" {
		t.Fatal("marked done without WebP: it must run again once ffmpeg has it")
	}
}

func TestBackfillImageVariantsResumes(t *testing.T) {
	e := newMenv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The first batch (100 items) goes through, the next one is cancelled.
	r := &countingResizer{cancelAfter: 101, cancel: cancel}
	e.store.Resizer = r
	var keys []string
	for i := range 250 {
		id := e.insert("movie", nil, fmt.Sprint(i), nil, nil, nil, "ok")
		k := fmt.Sprintf("%032x", i+1)
		os.MkdirAll(e.store.Dir, 0o755)
		os.WriteFile(filepath.Join(e.store.Dir, k+".jpg"), []byte("x"), 0o644)
		e.setImages(id, k, "", "", "")
		keys = append(keys, k)
	}
	if _, err := e.m.BackfillImageVariants(ctx); err == nil {
		t.Fatal("no error after cancel")
	}
	saved := e.backfillSetting()
	if saved == "" || saved == "done" {
		t.Fatalf("resume point %q", saved)
	}
	// The next run continues after the saved point and finishes.
	r2 := &countingResizer{}
	e.store.Resizer = r2
	if _, err := e.m.BackfillImageVariants(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r2.n != 150 || e.backfillSetting() != "done" {
		t.Fatalf("second run resized %d (want the 150 after the first batch), setting %q", r2.n, e.backfillSetting())
	}
	for _, k := range keys {
		if !e.store.HasVariants(k, "poster") {
			t.Errorf("%s has no variant", k)
		}
	}
}
