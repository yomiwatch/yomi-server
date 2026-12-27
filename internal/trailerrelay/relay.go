// Package trailerrelay passes a YouTube HLS stream on to Yomi's players.
//
// YouTube binds its manifest and segment URLs to the IP address that asked
// for them, so the server fetches them itself. Every playlist it fetches is
// rewritten so that each URI in it points back at the relay; the relay only
// ever fetches URLs it found in such a playlist (or the master it was given),
// so it is no open proxy.
package trailerrelay

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionTTL   = 6 * time.Hour
	maxSessions  = 256
	maxURLs      = 50_000  // upstream URLs per session
	maxPlaylist  = 4 << 20 // bytes
	maxHeight    = 1080
	masterName   = "master.m3u8"
	playlistExt  = ".m3u8"
	mpegurlType  = "application/vnd.apple.mpegurl"
	maxRedirects = 5
)

// Relay serves registered HLS streams. Mount it at Prefix. Safe for
// concurrent use.
type Relay struct {
	Client *http.Client     // nil = http.DefaultClient
	Now    func() time.Time // nil = time.Now
	Prefix string           // path the relay is mounted at, e.g. "/api/v1/trailers/relay/"

	// Allow says whether an upstream URL may be fetched; nil = https on a
	// host ending in .googlevideo.com or .youtube.com. For tests.
	Allow func(u *url.URL) bool

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	created time.Time
	urls    []upstream     // index = n in the relay path; 0 is the master
	index   map[string]int // upstream URL -> n
}

type upstream struct {
	url      string
	playlist bool
}

// AllowYouTube is the default Allow: https on YouTube's own hosts.
func AllowYouTube(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return strings.HasSuffix(h, ".googlevideo.com") || strings.HasSuffix(h, ".youtube.com")
}

// Start registers the HLS master playlist masterURL and returns the path
// clients play: {Prefix}{id}/master.m3u8. The id is random and unguessable;
// it stops working after 6 hours.
func (r *Relay) Start(masterURL string) string {
	id := newID()
	now := r.now()
	s := &session{created: now, index: map[string]int{}}
	s.add(masterURL, true)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]*session{}
	}
	for k, old := range r.sessions {
		if now.Sub(old.created) >= sessionTTL {
			delete(r.sessions, k)
		}
	}
	for len(r.sessions) >= maxSessions {
		var oldest string
		for k, old := range r.sessions {
			if oldest == "" || old.created.Before(r.sessions[oldest].created) {
				oldest = k
			}
		}
		delete(r.sessions, oldest)
	}
	r.sessions[id] = s
	return r.Prefix + id + "/" + masterName
}

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// add registers u (if new) and returns its n.
func (s *session) add(u string, playlist bool) (int, bool) {
	if n, ok := s.index[u]; ok {
		if playlist {
			s.urls[n].playlist = true
		}
		return n, true
	}
	if len(s.urls) >= maxURLs {
		return 0, false
	}
	s.urls = append(s.urls, upstream{url: u, playlist: playlist})
	s.index[u] = len(s.urls) - 1
	return len(s.urls) - 1, true
}

func (r *Relay) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Relay) allow(u *url.URL) bool {
	if r.Allow != nil {
		return r.Allow(u)
	}
	return AllowYouTube(u)
}

// client is r.Client, made to follow only redirects that Allow accepts.
func (r *Relay) client() *http.Client {
	c := http.DefaultClient
	if r.Client != nil {
		c = r.Client
	}
	cc := *c
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		if !r.allow(req.URL) {
			return errors.New("redirect to a host that is not allowed")
		}
		return nil
	}
	return &cc
}

// lookup finds upstream n of session id.
func (r *Relay) lookup(id string, n int) (upstream, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return upstream{}, false
	}
	if r.now().Sub(s.created) >= sessionTTL {
		delete(r.sessions, id)
		return upstream{}, false
	}
	if n < 0 || n >= len(s.urls) {
		return upstream{}, false
	}
	return s.urls[n], true
}

// ServeHTTP serves {Prefix}{id}/master.m3u8 and {Prefix}{id}/{n}[.ext].
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	switch req.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Range")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		h.Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")

	rest, ok := strings.CutPrefix(req.URL.Path, r.Prefix)
	id, name, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 || id == "" || strings.Contains(name, "/") {
		http.NotFound(w, req)
		return
	}
	n, ok := parseName(name)
	if !ok {
		http.NotFound(w, req)
		return
	}
	up, ok := r.lookup(id, n)
	if !ok {
		http.NotFound(w, req)
		return
	}
	r.relay(w, req, id, up)
}

// parseName turns "master.m3u8" into 0 and "12", "12.m3u8" or "12.ts" into 12.
func parseName(name string) (int, bool) {
	if name == masterName {
		return 0, true
	}
	base, _, _ := strings.Cut(name, ".")
	if base == "" || len(base) > 9 || strings.TrimLeft(base, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(base)
	return n, err == nil && n > 0
}

func (r *Relay) relay(w http.ResponseWriter, req *http.Request, id string, up upstream) {
	u, err := url.Parse(up.url)
	if err != nil || !r.allow(u) {
		http.Error(w, "upstream not allowed", http.StatusBadGateway)
		return
	}
	method := req.Method
	if up.playlist {
		method = http.MethodGet // a playlist is always read to be rewritten
	}
	out, err := http.NewRequestWithContext(req.Context(), method, up.url, nil)
	if err != nil {
		http.Error(w, "bad upstream", http.StatusBadGateway)
		return
	}
	if !up.playlist {
		if rg := req.Header.Get("Range"); rg != "" {
			out.Header.Set("Range", rg)
		}
	}
	resp, err := r.client().Do(out)
	if err != nil {
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		http.Error(w, "upstream answered "+strconv.Itoa(resp.StatusCode), http.StatusBadGateway)
		return
	}

	if up.playlist || (resp.StatusCode == http.StatusOK && isMpegURL(resp.Header.Get("Content-Type"))) {
		r.servePlaylist(w, req, id, u, resp.Body)
		return
	}

	h := w.Header()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if req.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

func isMpegURL(ct string) bool {
	return strings.Contains(strings.ToLower(ct), "mpegurl")
}

func (r *Relay) servePlaylist(w http.ResponseWriter, req *http.Request, id string, base *url.URL, body io.Reader) {
	b, err := io.ReadAll(io.LimitReader(body, maxPlaylist+1))
	if err != nil {
		http.Error(w, "upstream read failed", http.StatusBadGateway)
		return
	}
	if len(b) > maxPlaylist || !bytes.HasPrefix(bytes.TrimLeft(b, "\ufeff \t\r\n"), []byte("#EXTM3U")) {
		http.Error(w, "upstream is no playlist", http.StatusBadGateway)
		return
	}

	r.mu.Lock()
	s, ok := r.sessions[id]
	var out []byte
	if ok {
		out, err = rewrite(string(b), base, func(u *url.URL, playlist bool) (string, error) {
			if !r.allow(u) {
				return "", errNotAllowed
			}
			n, ok := s.add(u.String(), playlist)
			if !ok {
				return "", errTooMany
			}
			return r.Prefix + id + "/" + strconv.Itoa(n) + ext(u, playlist), nil
		})
	}
	r.mu.Unlock()
	if !ok {
		http.NotFound(w, req)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	h := w.Header()
	h.Set("Content-Type", mpegurlType)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	if req.Method != http.MethodHead {
		_, _ = w.Write(out)
	}
}

var (
	errNotAllowed = errors.New("playlist lists a URL that is not allowed")
	errTooMany    = errors.New("too many URLs in this stream")
)

// ext is the file extension of a relay path: .m3u8 for playlists, otherwise
// the upstream's own short extension (.ts, .aac, .mp4), if any.
func ext(u *url.URL, playlist bool) string {
	if playlist {
		return playlistExt
	}
	e := strings.ToLower(path.Ext(u.Path))
	if len(e) < 2 || len(e) > 5 || strings.Trim(e[1:], "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		return ""
	}
	return e
}
