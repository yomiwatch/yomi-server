// Package images slaat gedownloade afbeeldingen (posters, achtergronden,
// logo's, stills) lokaal op onder een willekeurige, onraadbare sleutel.
package images

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// maxSize is de maximale grootte van één afbeelding.
const maxSize = 25 << 20

// exts zijn de toegestane bestandsextensies, in zoekvolgorde voor Path.
var exts = []string{".jpg", ".png", ".webp", ".svg"}

var contentTypes = map[string]string{
	"image/jpeg":    ".jpg",
	"image/png":     ".png",
	"image/webp":    ".webp",
	"image/svg+xml": ".svg",
}

// Store bewaart afbeeldingen in Dir als <sleutel>.<ext>.
type Store struct {
	Dir    string
	Client *http.Client
}

// New geeft een Store die afbeeldingen in dir opslaat.
func New(dir string) *Store {
	return &Store{Dir: dir, Client: &http.Client{Timeout: 30 * time.Second}}
}

// Fetch downloadt de afbeelding op rawURL en geeft de nieuwe sleutel terug.
func (s *Store) Fetch(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("afbeelding ophalen: %w", err)
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("afbeelding ophalen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("afbeelding ophalen: status %d", resp.StatusCode)
	}
	ext := extFor(rawURL, resp.Header.Get("Content-Type"))
	if ext == "" {
		return "", fmt.Errorf("afbeelding ophalen: onbekend type %q", resp.Header.Get("Content-Type"))
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", fmt.Errorf("afbeeldingenmap maken: %w", err)
	}
	key, err := newKey()
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("afbeelding opslaan: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op na een geslaagde rename
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxSize+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("afbeelding opslaan: %w", err)
	}
	if n > maxSize {
		return "", fmt.Errorf("afbeelding te groot")
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, key+ext)); err != nil {
		return "", fmt.Errorf("afbeelding opslaan: %w", err)
	}
	return key, nil
}

// Path geeft het bestandspad bij key, als die afbeelding bestaat.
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

// Remove verwijdert de afbeelding bij key (als die bestaat).
func (s *Store) Remove(key string) {
	if p, ok := s.Path(key); ok {
		os.Remove(p)
	}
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
		return "", fmt.Errorf("sleutel maken: %w", err)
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
