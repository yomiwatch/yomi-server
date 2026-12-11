package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/lowprio"
)

// Widths are the widths of the resized WebP versions ("variants") of each
// image kind, made once when an image is downloaded. A source narrower
// than a width is never upscaled: that variant keeps the source size.
var Widths = map[string][]int{
	"backdrop": {1920, 960},
	"poster":   {500, 248}, // 500: the web app on high-density screens (srcset)
	"logo":     {640, 300},
	"still":    {960},
}

// alphaKinds keep their alpha channel (logos are PNGs with transparency).
var alphaKinds = map[string]bool{"logo": true}

// allWidths are all variant widths, ascending (for Variant).
var allWidths = func() []int {
	var out []int
	for _, ws := range Widths {
		for _, w := range ws {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	slices.Sort(out)
	return out
}()

// Resizer writes WebP versions of images.
type Resizer interface {
	// Resize writes src as WebP to dst, at most width pixels wide (keeping
	// the aspect ratio, never upscaling); alpha keeps transparency.
	Resize(ctx context.Context, src, dst string, width int, alpha bool) error
	// Available reports (as an error) why resizing cannot work, e.g. an
	// ffmpeg without the libwebp encoder.
	Available(ctx context.Context) error
}

// FFmpeg resizes with ffmpeg's libwebp encoder at quality 80. The ffmpeg
// process runs single-threaded at the lowest CPU priority, so it does not
// slow down scans, playback or the admin API.
type FFmpeg struct {
	Path string // ffmpeg binary
}

const resizeTimeout = 60 * time.Second

// Resize implements Resizer.
func (f FFmpeg) Resize(ctx context.Context, src, dst string, width int, alpha bool) error {
	ctx, cancel := context.WithTimeout(ctx, resizeTimeout)
	defer cancel()
	pixFmt := "yuv420p"
	if alpha {
		pixFmt = "yuva420p"
	}
	vf := "scale='min(iw," + strconv.Itoa(width) + ")':-1:flags=lanczos,format=" + pixFmt
	cmd := exec.CommandContext(ctx, f.Path, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-threads", "1", "-filter_threads", "1", "-i", src, "-vf", vf, "-frames:v", "1",
		"-c:v", "libwebp", "-quality", "80", "-f", "webp", dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("resize image: %w", err)
	}
	lowprio.Process(cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("resize image: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Available implements Resizer: ffmpeg must have the libwebp encoder.
func (f FFmpeg) Available(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, f.Path, "-hide_banner", "-encoders").Output()
	if err != nil {
		return fmt.Errorf("run %s: %w", f.Path, err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if fs := strings.Fields(line); len(fs) >= 2 && fs[1] == "libwebp" {
			return nil
		}
	}
	return fmt.Errorf("%s has no libwebp encoder", f.Path)
}

func (s *Store) variantPath(key string, width int) string {
	return filepath.Join(s.Dir, key+".w"+strconv.Itoa(width)+".webp")
}

// resizable reports whether the image at p gets variants (not SVG).
func resizable(p string) bool { return !strings.EqualFold(filepath.Ext(p), ".svg") }

// HasVariants reports whether every variant of kind exists for key (or the
// image needs none: SVG, or an unknown kind). A missing image has none.
func (s *Store) HasVariants(key, kind string) bool {
	p, ok := s.Path(key)
	if !ok {
		return false
	}
	if !resizable(p) {
		return true
	}
	for _, w := range Widths[kind] {
		if fi, err := os.Stat(s.variantPath(key, w)); err != nil || !fi.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// ErrRemoved means the image was removed (replaced) before or while its
// variants were made.
var ErrRemoved = errors.New("image removed")

// MakeVariants writes the missing variants of kind for key. It needs a
// Resizer; without one (or for SVG) it does nothing.
func (s *Store) MakeVariants(ctx context.Context, key, kind string) error {
	src, ok := s.Path(key)
	if !ok {
		return fmt.Errorf("image %s: %w", key, ErrRemoved)
	}
	if s.Resizer == nil || !resizable(src) {
		return nil
	}
	var errs []error
	for _, w := range Widths[kind] {
		dst := s.variantPath(key, w)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := s.makeVariant(ctx, src, dst, w, alphaKinds[kind]); err != nil {
			errs = append(errs, fmt.Errorf("width %d: %w", w, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Store) makeVariant(ctx context.Context, src, dst string, width int, alpha bool) error {
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*.webp")
	if err != nil {
		return fmt.Errorf("resize image: %w", err)
	}
	tmp.Close()
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := s.Resizer.Resize(ctx, src, tmp.Name(), width, alpha); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return fmt.Errorf("store resized image: %w", err)
	}
	// Remove deletes the image before its variants: if the image went away
	// meanwhile, this variant may have been missed, so it goes too.
	if _, err := os.Stat(src); err != nil {
		os.Remove(dst)
		return fmt.Errorf("while resizing: %w", ErrRemoved)
	}
	return nil
}

// Variant returns the path of the WebP variant of key for width w: the
// one with exactly that width, else the nearest larger one. false: no such
// variant, the caller serves the original.
func (s *Store) Variant(key string, w int) (string, bool) {
	if !validKey(key) || w <= 0 {
		return "", false
	}
	for _, vw := range allWidths {
		if vw < w {
			continue
		}
		p := s.variantPath(key, vw)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

func (s *Store) removeVariants(key string) {
	for _, w := range allWidths {
		os.Remove(s.variantPath(key, w))
	}
}
