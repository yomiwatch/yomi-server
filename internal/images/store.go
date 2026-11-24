// Package images stores downloaded images (posters, backdrops, logos,
// stills) locally under a random, unguessable key.
package images

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// maxSize is the maximum size of one image.
const maxSize = 25 << 20

// exts are the allowed file extensions, in lookup order for Path.
var exts = []string{".jpg", ".png", ".webp", ".svg"}

var contentTypes = map[string]string{
	"image/jpeg":    ".jpg",
	"image/png":     ".png",
	"image/webp":    ".webp",
	"image/svg+xml": ".svg",
}

// Store keeps images in Dir as <key>.<ext>, and their resized WebP
// versions (see Widths) as <key>.w<width>.webp.
type Store struct {
	Dir    string
	Client *http.Client
	// Resizer makes the resized versions; nil: none are made.
	Resizer Resizer
	// Log receives failed resizes (they never fail a download); nil: discarded.
	Log *slog.Logger
}

// New returns a Store that keeps images in dir.
func New(dir string) *Store {
	return &Store{Dir: dir, Client: &http.Client{Timeout: 30 * time.Second}}
}

// Fetch downloads the image at rawURL and returns the new key. For a kind
// of Widths (poster, backdrop, logo, still) it then also makes the resized
// versions; a failed resize is logged, the image itself stays usable.
func (s *Store) Fetch(ctx context.Context, rawURL, kind string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("fetch image: %w", err)
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("fetch image: status %d", resp.StatusCode)
	}
	ext := extFor(rawURL, resp.Header.Get("Content-Type"))
	if ext == "" {
		return "", fmt.Errorf("fetch image: unknown type %q", resp.Header.Get("Content-Type"))
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", fmt.Errorf("create image folder: %w", err)
	}
	key, err := newKey()
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxSize+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}
	if n > maxSize {
		return "", errors.New("image too large")
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, key+ext)); err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}
	if err := s.MakeVariants(ctx, key, kind); err != nil && s.Log != nil {
		s.Log.Warn("resizing image failed; the original is served instead", "key", key, "kind", kind, "err", err)
	}
	return key, nil
}

// Path returns the file path for key, if that image exists.
func (s *Store) Path(key string) (string, bool) {
	if !validKey(key) {
		return "", false
	}
	for _, ext := range exts {
		p := filepath.Join(s.Dir, key+ext)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// Remove deletes the image for key (if it exists) and its resized versions.
// The image goes first, see makeVariant.
func (s *Store) Remove(key string) {
	if !validKey(key) {
		return
	}
	if p, ok := s.Path(key); ok {
		os.Remove(p)
	}
	s.removeVariants(key)
}

func extFor(rawURL, contentType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(path.Ext(u.Path))
		if ext == ".jpeg" {
			ext = ".jpg"
		}
		for _, e := range exts {
			if e == ext {
				return ext
			}
		}
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	return contentTypes[mt]
}

func newKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("create key: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func validKey(key string) bool {
	if len(key) != 32 {
		return false
	}
	for _, c := range key {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
