package images

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func imageServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing.jpg":
			http.NotFound(w, r)
		case "/noext":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("png-data"))
		default:
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("img:" + r.URL.Path))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

var keyRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestFetchAndPath(t *testing.T) {
	srv := imageServer(t)
	dir := filepath.Join(t.TempDir(), "images")
	s := New(dir)
	key, err := s.Fetch(context.Background(), srv.URL+"/w780/abc.jpg")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !keyRE.MatchString(key) {
		t.Fatalf("key %q is not 32 hex characters", key)
	}
	p, ok := s.Path(key)
	if !ok {
		t.Fatal("Path does not find the stored image")
	}
	if filepath.Dir(p) != dir || filepath.Ext(p) != ".jpg" {
		t.Fatalf("path %q", p)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "img:/w780/abc.jpg" {
		t.Fatalf("content %q", b)
	}
	key2, err := s.Fetch(context.Background(), srv.URL+"/w780/abc.jpg")
	if err != nil || key2 == key {
		t.Fatalf("second Fetch must return a new key: %q %v", key2, err)
	}
}

func TestFetchExtFromContentType(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	key, err := s.Fetch(context.Background(), srv.URL+"/noext")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := s.Path(key)
	if !ok || filepath.Ext(p) != ".png" {
		t.Fatalf("path %q ok=%v", p, ok)
	}
}

func TestFetchErrorStatus(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	if _, err := s.Fetch(context.Background(), srv.URL+"/missing.jpg"); err == nil {
		t.Fatal("expected an error on 404")
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 0 {
		t.Fatalf("expected no files, got %d", len(entries))
	}
}

func TestPathRejectsBadKeys(t *testing.T) {
	s := New(t.TempDir())
	for _, k := range []string{"", "../etc/passwd", "abc", "0123456789abcdef0123456789abcdeg", "0123456789abcdef0123456789abcdef"} {
		if _, ok := s.Path(k); ok {
			t.Errorf("Path(%q) returned ok", k)
		}
	}
}

func TestRemove(t *testing.T) {
	srv := imageServer(t)
	s := New(t.TempDir())
	key, err := s.Fetch(context.Background(), srv.URL+"/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	s.Remove(key)
	if _, ok := s.Path(key); ok {
		t.Fatal("image still present after Remove")
	}
	s.Remove("../../x") // must do nothing
}

func TestFetchTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(make([]byte, maxSize+1))
	}))
	t.Cleanup(srv.Close)
	s := New(t.TempDir())
	if _, err := s.Fetch(context.Background(), srv.URL+"/big.png"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
