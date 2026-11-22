package tmdb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const testKey = "geheime-sleutel-123"

// fakeTMDB is een nep-TMDB: antwoorden per pad (en optioneel taal).
type fakeTMDB struct {
	mu       sync.Mutex
	routes   map[string]any // "pad" of "pad|taal"
	requests []*http.Request
	status   map[string][]int // pad → statuscodes die eerst worden teruggegeven
	srv      *httptest.Server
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

// imgServer is een nep-afbeeldingenserver die opvraagde paden bijhoudt.
type imgServer struct {
	mu    sync.Mutex
	paths []string
	srv   *httptest.Server
}

func newImgServer(t *testing.T) *imgServer {
	t.Helper()
	s := &imgServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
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

func newTestClient(f *fakeTMDB, img *imgServer) *Client {
	imgBase := "http://unused"
	if img != nil {
		imgBase = img.srv.URL
	}
	return New(func() string { return testKey }, f.srv.URL, imgBase)
}
