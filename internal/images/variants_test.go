package images

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeResizer writes "webp <width> <alpha>" instead of encoding.
type fakeResizer struct {
	mu          sync.Mutex
	calls       []string // "<width>/<alpha>"
	fail        map[int]bool
	unavailable bool
}

func (f *fakeResizer) Resize(_ context.Context, src, dst string, width int, alpha bool) error {
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf("%d/%v", width, alpha))
	fail := f.fail[width]
	f.mu.Unlock()
	if fail {
		return errors.New("encode failed")
	}
	if _, err := os.Stat(src); err != nil {
		return err
	}
	return os.WriteFile(dst, fmt.Appendf(nil, "webp %d %v", width, alpha), 0o644)
}

func (f *fakeResizer) Available(context.Context) error {
	if f.unavailable {
		return errors.New("no libwebp")
	}
	return nil
}

func (f *fakeResizer) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestMakeVariantsPerKind(t *testing.T) {
	srv := imageServer(t)
	for _, c := range []struct {
		kind   string
		widths []string
		alpha  bool
	}{
		{"backdrop", []string{"w1920", "w960"}, false},
		{"poster", []string{"w500", "w248"}, false},
		{"logo", []string{"w640", "w300"}, true},
		{"still", []string{"w960"}, false},
	} {
		r := &fakeResizer{}
		s := New(t.TempDir())
		s.Resizer = r
		key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Calls(); len(got) != 0 {
			t.Fatalf("Fetch resized: %v", got)
		}
		if err := s.MakeVariants(context.Background(), key, c.kind); err != nil {
			t.Fatal(err)
		}
		want := []string{key + ".jpg"}
		var calls []string
		for _, w := range c.widths {
			want = append(want, key+"."+w+".webp")
			calls = append(calls, fmt.Sprintf("%s/%v", strings.TrimPrefix(w, "w"), c.alpha))
		}
		sort.Strings(want)
		if got := files(t, s.Dir); !slices.Equal(got, want) {
			t.Errorf("%s: files = %v, want %v", c.kind, got, want)
		}
		if got := r.Calls(); !slices.Equal(got, calls) {
			t.Errorf("%s: resize calls = %v, want %v", c.kind, got, calls)
		}
	}
}

func TestMakeVariantsWithoutResizerOrKind(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MakeVariants(context.Background(), key, "poster"); err != nil {
		t.Fatal(err)
	}
	r := &fakeResizer{}
	s.Resizer = r
	if err := s.MakeVariants(context.Background(), key, ""); err != nil || len(r.Calls()) != 0 {
		t.Fatalf("err %v, calls %v", err, r.Calls())
	}
	if got := files(t, s.Dir); len(got) != 1 {
		t.Fatalf("files = %v", got)
	}
}

func TestMakeVariantsKeepsOthersWhenOneFails(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	s.Resizer = &fakeResizer{fail: map[int]bool{1920: true}}
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MakeVariants(context.Background(), key, "backdrop"); err == nil {
		t.Fatal("no error for the failed width")
	}
	want := []string{key + ".jpg", key + ".w960.webp"}
	if got := files(t, s.Dir); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if s.HasVariants(key, "backdrop") {
		t.Fatal("HasVariants true with one missing")
	}
}

func TestSVGGetsNoVariants(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte("<svg/>"))
	}))
	t.Cleanup(srv.Close)
	r := &fakeResizer{}
	s := New(t.TempDir())
	s.Resizer = r
	key, err := s.Fetch(context.Background(), srv.URL+"/logo.svg")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MakeVariants(context.Background(), key, "logo"); err != nil || len(r.Calls()) != 0 {
		t.Fatalf("err %v, calls %v", err, r.Calls())
	}
	if !s.HasVariants(key, "logo") {
		t.Fatal("an SVG needs no variants, so it has all it needs")
	}
}

func TestMakeVariantsOnlyMissing(t *testing.T) {
	srv := imageServer(t)
	r := &fakeResizer{}
	s := New(t.TempDir())
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if s.HasVariants(key, "backdrop") {
		t.Fatal("HasVariants without variants")
	}
	s.Resizer = r
	os.WriteFile(filepath.Join(s.Dir, key+".w1920.webp"), []byte("old"), 0o644)
	if err := s.MakeVariants(context.Background(), key, "backdrop"); err != nil {
		t.Fatal(err)
	}
	if got := r.Calls(); !slices.Equal(got, []string{"960/false"}) {
		t.Fatalf("calls = %v", got)
	}
	if !s.HasVariants(key, "backdrop") {
		t.Fatal("HasVariants false after MakeVariants")
	}
	if err := s.MakeVariants(context.Background(), strings.Repeat("0", 32), "backdrop"); err == nil {
		t.Fatal("MakeVariants of a missing image must fail")
	}
}

func TestVariantPicksNearestLargerElseOriginal(t *testing.T) {
	s := New(t.TempDir())
	key := strings.Repeat("a", 32)
	os.MkdirAll(s.Dir, 0o755)
	for _, n := range []string{key + ".jpg", key + ".w960.webp", key + ".w1920.webp"} {
		os.WriteFile(filepath.Join(s.Dir, n), []byte("x"), 0o644)
	}
	for _, c := range []struct {
		w    int
		want string
	}{
		{960, ".w960.webp"}, {1920, ".w1920.webp"}, {248, ".w960.webp"}, {961, ".w1920.webp"},
		{1, ".w960.webp"}, {1921, ""}, {4000, ""},
	} {
		p, ok := s.Variant(key, c.w)
		if c.want == "" {
			if ok {
				t.Errorf("w=%d: got %s, want the original", c.w, p)
			}
			continue
		}
		if !ok || p != filepath.Join(s.Dir, key+c.want) {
			t.Errorf("w=%d: got %q %v, want %s", c.w, p, ok, c.want)
		}
	}
	for _, k := range []string{"../x", strings.Repeat("b", 32)} {
		if _, ok := s.Variant(k, 960); ok {
			t.Errorf("Variant(%q) ok", k)
		}
	}
}

func TestRemoveDeletesVariants(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	s.Resizer = &fakeResizer{}
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.Fetch(context.Background(), srv.URL+"/b.jpg")
	s.MakeVariants(context.Background(), key, "backdrop")
	s.MakeVariants(context.Background(), other, "poster")
	s.Remove(key)
	want := []string{other + ".jpg", other + ".w248.webp", other + ".w500.webp"}
	if got := files(t, s.Dir); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

// A variant finished after its image was removed is removed too.
func TestVariantOfRemovedImageIsDropped(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Path(key)
	s.Resizer = resizeFunc(func(src, dst string) error {
		os.Remove(p) // the image goes while the variant is being made
		return os.WriteFile(dst, []byte("webp"), 0o644)
	})
	if err := s.MakeVariants(context.Background(), key, "poster"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("err = %v, want ErrRemoved", err)
	}
	if got := files(t, s.Dir); len(got) != 0 {
		t.Fatalf("files = %v", got)
	}
	if err := s.MakeVariants(context.Background(), key, "poster"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("missing image: err = %v, want ErrRemoved", err)
	}
}

type resizeFunc func(src, dst string) error

func (f resizeFunc) Resize(_ context.Context, src, dst string, _ int, _ bool) error {
	return f(src, dst)
}
func (f resizeFunc) Available(context.Context) error { return nil }

// testFFmpeg returns an ffmpeg with libwebp (YOMI_TEST_FFMPEG or ffmpeg on
// PATH), or skips.
func testFFmpeg(t *testing.T) FFmpeg {
	t.Helper()
	bin := os.Getenv("YOMI_TEST_FFMPEG")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("ffmpeg"); err != nil {
			t.Skip("ffmpeg not found")
		}
	}
	f := FFmpeg{Path: bin}
	if err := f.Available(context.Background()); err != nil {
		t.Skipf("ffmpeg without WebP: %v", err)
	}
	return f
}

func writePNG(t *testing.T, path string, w, h int, alpha bool) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			if alpha && x < w/2 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 128, a})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// webpInfo reads width, height and whether the file has an alpha channel
// from a WebP header (VP8X with the alpha flag, or VP8L).
func webpInfo(t *testing.T, path string) (w, h int, alpha bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		t.Fatalf("%s is not a WebP file", path)
	}
	switch string(b[12:16]) {
	case "VP8X":
		alpha = b[20]&0x10 != 0
		w = 1 + int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h = 1 + int(b[27]) | int(b[28])<<8 | int(b[29])<<16
	case "VP8 ":
		w = int(b[26]) | int(b[27]&0x3f)<<8
		h = int(b[28]) | int(b[29]&0x3f)<<8
	case "VP8L":
		bits := uint32(b[21]) | uint32(b[22])<<8 | uint32(b[23])<<16 | uint32(b[24])<<24
		w, h, alpha = int(bits&0x3fff)+1, int(bits>>14&0x3fff)+1, bits>>28&1 != 0
	default:
		t.Fatalf("unknown WebP chunk %q", b[12:16])
	}
	return w, h, alpha
}

func TestFFmpegResizeIntegration(t *testing.T) {
	f := testFFmpeg(t)
	dir := t.TempDir()
	big, small, logo := filepath.Join(dir, "big.png"), filepath.Join(dir, "small.png"), filepath.Join(dir, "logo.png")
	writePNG(t, big, 1280, 720, false)
	writePNG(t, small, 500, 280, false)
	writePNG(t, logo, 800, 300, true)
	for _, c := range []struct {
		src          string
		width        int
		alpha        bool
		wantW, wantH int
	}{
		{big, 960, false, 960, 540},
		{small, 960, false, 500, 280}, // never upscaled
		{logo, 300, true, 300, 112},
	} {
		dst := filepath.Join(dir, fmt.Sprintf("out-%d-%s.webp", c.width, filepath.Base(c.src)))
		if err := f.Resize(context.Background(), c.src, dst, c.width, c.alpha); err != nil {
			t.Fatalf("%s: %v", c.src, err)
		}
		w, h, alpha := webpInfo(t, dst)
		if w != c.wantW || (h != c.wantH && h != c.wantH+1) || alpha != c.alpha {
			t.Errorf("%s at %d: %dx%d alpha=%v, want %dx%d alpha=%v", filepath.Base(c.src), c.width, w, h, alpha, c.wantW, c.wantH, c.alpha)
		}
	}
}

func TestFFmpegAvailableWithoutBinary(t *testing.T) {
	if err := (FFmpeg{Path: filepath.Join(t.TempDir(), "nope")}).Available(context.Background()); err == nil {
		t.Fatal("Available without ffmpeg")
	}
}
