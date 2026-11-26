package tmdb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const testKey = "secret-key-123"

// fakeTMDB is a fake TMDB: responses per path (and optionally language).
type fakeTMDB struct {
	mu       sync.Mutex
	routes   map[string]any // "path" or "path|language"
	requests []*http.Request
	status   map[string][]int // path → status codes returned first
	srv      *httptest.Server
	// hook, when set, runs for every request before it is answered.
	hook func(r *http.Request)
}

func newFakeTMDB(t *testing.T) *fakeTMDB {
	t.Helper()
	f := &fakeTMDB{routes: map[string]any{}, status: map[string][]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTMDB) set(path, lang string, body any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := path
	if lang != "" {
		k += "|" + lang
	}
	f.routes[k] = body
}

func (f *fakeTMDB) serve(w http.ResponseWriter, r *http.Request) {
	if f.hook != nil {
		f.hook(r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	if r.URL.Query().Get("api_key") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"status_message":"Invalid API key"}`))
		return
	}
	if codes := f.status[r.URL.Path]; len(codes) > 0 {
		f.status[r.URL.Path] = codes[1:]
		if codes[0] == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		w.WriteHeader(codes[0])
		return
	}
	body, ok := f.routes[r.URL.Path+"|"+r.URL.Query().Get("language")]
	if !ok {
		body, ok = f.routes[r.URL.Path]
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"status_message":"not found"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(body)
}

func (f *fakeTMDB) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r.URL.Path, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeTMDB) last(path string) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i].URL.Path == path {
			return f.requests[i]
		}
	}
	return nil
}

// imgServer is a fake image server that records requested paths.
type imgServer struct {
	mu    sync.Mutex
	paths []string
	srv   *httptest.Server
	big   map[string]bool // paths answered with an image over the size limit
}

func newImgServer(t *testing.T) *imgServer {
	t.Helper()
	s := &imgServer{big: map[string]bool{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		big := s.big[r.URL.Path]
		s.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		if big {
			w.Write(make([]byte, 26<<20))
			return
		}
		w.Write([]byte("img:" + r.URL.Path))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *imgServer) requested() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// newTestClient is a client of the fake TMDB with metadata language nl-NL,
// which the fixtures are written for (Dutch titles, English fallback);
// language_test.go covers the default.
func newTestClient(f *fakeTMDB, img *imgServer) *Client {
	imgBase := "http://unused"
	if img != nil {
		imgBase = img.srv.URL
	}
	c := New(func() string { return testKey }, f.srv.URL, imgBase)
	c.SetLanguage(func() string { return "nl-NL" })
	return c
}
