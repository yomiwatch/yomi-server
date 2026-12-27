package trailerrelay

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const prefix = "/api/v1/trailers/relay/"

// fakeUpstream serves files by path and records every request.
type fakeUpstream struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]string // path -> body; .m3u8 served as mpegurl
	seen  []string
}

func newUpstream(t *testing.T, files map[string]string) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{files: files}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seen = append(f.seen, r.URL.RequestURI())
		body, ok := f.files[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		} else {
			w.Header().Set("Content-Type", "video/mp2t")
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeUpstream) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newRelay(up *fakeUpstream) (*Relay, *clock) {
	host := strings.TrimPrefix(up.URL, "http://")
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	return &Relay{
		Client: up.Client(),
		Now:    c.now,
		Prefix: prefix,
		Allow:  func(u *url.URL) bool { return u.Scheme == "http" && u.Host == host },
	}, c
}

func get(r *Relay, path string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

const master = `#EXTM3U
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-MEDIA:URI="audio/en.m3u8",TYPE=AUDIO,GROUP-ID="aud",NAME="English, original",DEFAULT=YES,AUTOSELECT=YES
#EXT-X-MEDIA:URI="/api/timedtext/en.m3u8",TYPE=SUBTITLES,GROUP-ID="subs",NAME="English",LANGUAGE="en"
#EXT-X-STREAM-INF:BANDWIDTH=1000000,CODECS="avc1.4d401f,mp4a.40.2",RESOLUTION=1280x720,AUDIO="aud",SUBTITLES="subs"
v720/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=4000000,CODECS="avc1.640028,mp4a.40.2",RESOLUTION=1920x1080,AUDIO="aud",SUBTITLES="subs"
/abs/v1080/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=16000000,CODECS="vp09.00.51.08",RESOLUTION=3840x2160,AUDIO="aud"
v2160/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=100,RESOLUTION=1x1
/api/hls_timedtext/sub.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=200000,RESOLUTION=1280x720,URI="iframes/720.m3u8"
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=900000,RESOLUTION=3840x2160,URI="iframes/2160.m3u8"
`

func TestMasterRewrite(t *testing.T) {
	up := newUpstream(t, map[string]string{"/m/master.m3u8": master, "/m/v720/index.m3u8": "#EXTM3U\n#EXT-X-ENDLIST\n"})
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	if !strings.HasPrefix(play, prefix) || !strings.HasSuffix(play, "/master.m3u8") {
		t.Fatalf("play path %s", play)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(play, prefix), "/master.m3u8")
	if len(id) < 22 {
		t.Errorf("id %q is too short to be unguessable", id)
	}

	w := get(r, play)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
		t.Errorf("content type %q", ct)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("headers %v", w.Header())
	}
	body := w.Body.String()
	t.Log(body)
	for _, gone := range []string{"SUBTITLES", "timedtext", "3840x2160", "v2160", "RESOLUTION=1x1", up.URL, "audio/en", "v720/"} {
		if strings.Contains(body, gone) {
			t.Errorf("master still has %q", gone)
		}
	}
	for _, kept := range []string{
		"#EXT-X-INDEPENDENT-SEGMENTS",
		`#EXT-X-MEDIA:URI="` + prefix + id + `/1.m3u8",TYPE=AUDIO,GROUP-ID="aud",NAME="English, original",DEFAULT=YES,AUTOSELECT=YES`,
		`#EXT-X-STREAM-INF:BANDWIDTH=1000000,CODECS="avc1.4d401f,mp4a.40.2",RESOLUTION=1280x720,AUDIO="aud"` + "\n" + prefix + id + "/2.m3u8\n",
		`RESOLUTION=1920x1080,AUDIO="aud"` + "\n" + prefix + id + "/3.m3u8\n",
		`#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=200000,RESOLUTION=1280x720,URI="` + prefix + id + `/4.m3u8"`,
	} {
		if !strings.Contains(body, kept) {
			t.Errorf("master lacks %q", kept)
		}
	}

	// Relative and absolute URIs resolve against the master's own URL.
	s := r.sessions[id]
	want := []string{up.URL + "/m/master.m3u8", up.URL + "/m/audio/en.m3u8", up.URL + "/m/v720/index.m3u8",
		up.URL + "/abs/v1080/index.m3u8", up.URL + "/m/iframes/720.m3u8"}
	if len(s.urls) != len(want) {
		t.Fatalf("registered %v", s.urls)
	}
	for i, u := range want {
		if s.urls[i].url != u || !s.urls[i].playlist {
			t.Errorf("url %d: %+v, want %s", i, s.urls[i], u)
		}
	}

	// Fetching the master twice registers nothing new.
	get(r, play)
	if len(s.urls) != len(want) {
		t.Errorf("second fetch registered again: %d", len(s.urls))
	}
	if w := get(r, prefix+id+"/2.m3u8"); w.Code != 200 || !strings.HasPrefix(w.Body.String(), "#EXTM3U") {
		t.Errorf("variant: %d %s", w.Code, w.Body)
	}
}

func TestMasterOnlyTallVariantsKept(t *testing.T) {
	m := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=9,RESOLUTION=3840x2160\nhi.m3u8\n"
	out, err := rewrite(m, mustURL("https://x.googlevideo.com/m/master.m3u8"), func(u *url.URL, _ bool) (string, error) {
		return "/r/" + u.Path, nil
	})
	if err != nil || !strings.Contains(string(out), "3840x2160") {
		t.Errorf("only variant dropped: %s %v", out, err)
	}
}

func TestMediaPlaylistRewrite(t *testing.T) {
	up := newUpstream(t, nil)
	media := fmt.Sprintf(`#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:5
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-MAP:URI="init.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="https://other.example/key",IV=0x1
#EXTINF:5.000,
seg/0.ts
#EXTINF:5.000,
%s/elsewhere/sq/1/file/seg.ts?x=1&y=2
#EXTINF:4.5,
../up/2.m4s
#EXT-X-ENDLIST
`, up.URL)
	media = strings.Replace(media, "https://other.example/key", up.URL+"/key", 1)
	up.files = map[string]string{
		"/m/master.m3u8":              "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1,RESOLUTION=640x360\nv/index.m3u8\n",
		"/m/v/index.m3u8":             strings.ReplaceAll(media, "\n", "\r\n"),
		"/m/v/init.mp4":               "INIT",
		"/m/v/seg/0.ts":               "SEG0",
		"/elsewhere/sq/1/file/seg.ts": "SEG1",
		"/m/up/2.m4s":                 "SEG2",
		"/key":                        "0123456789abcdef",
	}
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	id := strings.TrimSuffix(strings.TrimPrefix(play, prefix), "/master.m3u8")
	get(r, play)
	w := get(r, prefix+id+"/1.m3u8")
	if w.Code != 200 {
		t.Fatalf("media: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	p := prefix + id + "/"
	want := `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:5
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-MAP:URI="` + p + `2.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="` + p + `3",IV=0x1
#EXTINF:5.000,
` + p + `4.ts
#EXTINF:5.000,
` + p + `5.ts
#EXTINF:4.5,
` + p + `6.m4s
#EXT-X-ENDLIST
`
	if body != want {
		t.Errorf("media playlist:\n%s\nwant:\n%s", body, want)
	}
	if u := r.sessions[id].urls[5].url; u != up.URL+"/elsewhere/sq/1/file/seg.ts?x=1&y=2" {
		t.Errorf("absolute segment kept as %s", u)
	}
	for n, want := range map[string]string{"2.mp4": "INIT", "3": "0123456789abcdef", "4.ts": "SEG0", "5.ts": "SEG1", "6.m4s": "SEG2"} {
		w := get(r, p+n)
		if w.Code != 200 || w.Body.String() != want {
			t.Errorf("%s: %d %q", n, w.Code, w.Body)
		}
		if w.Header().Get("Cache-Control") == "no-store" {
			t.Errorf("%s: segment marked no-store", n)
		}
	}
}

func TestSegmentRange(t *testing.T) {
	up := newUpstream(t, map[string]string{
		"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\nseg.ts\n#EXT-X-ENDLIST\n",
		"/m/seg.ts":      "0123456789",
	})
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	get(r, play)
	seg := strings.TrimSuffix(play, "master.m3u8") + "1.ts"

	w := get(r, seg, "Range", "bytes=2-5")
	if w.Code != http.StatusPartialContent || w.Body.String() != "2345" {
		t.Fatalf("range: %d %q", w.Code, w.Body)
	}
	h := w.Header()
	if h.Get("Content-Range") != "bytes 2-5/10" || h.Get("Content-Length") != "4" || h.Get("Content-Type") != "video/mp2t" ||
		h.Get("Accept-Ranges") != "bytes" || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("headers %v", h)
	}
	if w := get(r, seg); w.Code != 200 || w.Body.String() != "0123456789" || w.Header().Get("Content-Length") != "10" {
		t.Errorf("whole: %d %q %v", w.Code, w.Body, w.Header())
	}
}

func TestUpstreamErrors(t *testing.T) {
	up := newUpstream(t, map[string]string{"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\nmissing.ts\n"})
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	get(r, play)
	if w := get(r, strings.TrimSuffix(play, "master.m3u8")+"1.ts"); w.Code != http.StatusBadGateway {
		t.Errorf("upstream 404: %d", w.Code)
	}
	gone := r.Start(up.URL + "/m/gone.m3u8")
	if w := get(r, gone); w.Code != http.StatusBadGateway {
		t.Errorf("missing master: %d", w.Code)
	}
	html := newUpstream(t, map[string]string{"/m/master.m3u8": "<html>not a playlist</html>"})
	r2, _ := newRelay(html)
	if w := get(r2, r2.Start(html.URL+"/m/master.m3u8")); w.Code != http.StatusBadGateway {
		t.Errorf("no playlist: %d", w.Code)
	}
}

func TestUnknown404(t *testing.T) {
	up := newUpstream(t, map[string]string{"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\na.ts\n"})
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	dir := strings.TrimSuffix(play, "master.m3u8")
	for _, p := range []string{
		prefix + "nope/master.m3u8",
		prefix + "nope/1.ts",
		dir + "1.ts", // not listed yet: the master was never fetched
		dir + "0",
		dir + "-1",
		dir + "99.ts",
		dir + "x.ts",
		dir,
		dir + "1/2",
		prefix,
		"/other" + play,
	} {
		if w := get(r, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if got := up.requested(); len(got) != 0 {
		t.Errorf("upstream asked for %v", got)
	}
}

func TestNeverFetchUnlisted(t *testing.T) {
	up := newUpstream(t, map[string]string{
		"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\na.ts\n",
		"/m/a.ts":        "A",
		"/secret":        "S",
	})
	r, _ := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	get(r, play)
	dir := strings.TrimSuffix(play, "master.m3u8")
	for _, p := range []string{dir + "2", dir + "2.ts", dir + "..%2Fsecret", dir + "1.ts?u=" + url.QueryEscape(up.URL+"/secret")} {
		if w := get(r, p); w.Body.String() == "S" {
			t.Errorf("%s fetched the secret", p)
		}
	}
	for _, s := range up.requested() {
		if strings.Contains(s, "secret") {
			t.Errorf("upstream asked for %s", s)
		}
	}

	// A playlist listing a host that is not allowed: refused, never fetched.
	evil := newUpstream(t, map[string]string{"/x.ts": "X"})
	up.mu.Lock()
	up.files["/m/evil.m3u8"] = "#EXTM3U\n#EXTINF:5,\n" + evil.URL + "/x.ts\n"
	up.mu.Unlock()
	if w := get(r, r.Start(up.URL+"/m/evil.m3u8")); w.Code != http.StatusBadGateway {
		t.Errorf("disallowed host listed: %d", w.Code)
	}
	if len(evil.requested()) != 0 {
		t.Errorf("disallowed host fetched")
	}
	// Nor is a master outside the allowed hosts.
	if w := get(r, r.Start(evil.URL+"/x.ts")); w.Code != http.StatusBadGateway || len(evil.requested()) != 0 {
		t.Errorf("disallowed master: %d", w.Code)
	}
}

func TestRedirectToDisallowedHost(t *testing.T) {
	evil := newUpstream(t, map[string]string{"/x.ts": "X"})
	up := newUpstream(t, nil)
	up.files = map[string]string{"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\nr.ts\n"}
	r, _ := newRelay(up)
	r.Client = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/m/r.ts" {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {evil.URL + "/x.ts"}},
				Body: io.NopCloser(bytes.NewReader(nil)), Request: req}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	play := r.Start(up.URL + "/m/master.m3u8")
	get(r, play)
	if w := get(r, strings.TrimSuffix(play, "master.m3u8")+"1.ts"); w.Code != http.StatusBadGateway {
		t.Errorf("redirect: %d", w.Code)
	}
	if len(evil.requested()) != 0 {
		t.Errorf("followed a redirect to a disallowed host")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExpiry(t *testing.T) {
	up := newUpstream(t, map[string]string{"/m/master.m3u8": "#EXTM3U\n#EXTINF:5,\na.ts\n"})
	r, clk := newRelay(up)
	play := r.Start(up.URL + "/m/master.m3u8")
	clk.add(sessionTTL - time.Minute)
	if w := get(r, play); w.Code != 200 {
		t.Fatalf("before 6 h: %d", w.Code)
	}
	clk.add(2 * time.Minute)
	if w := get(r, play); w.Code != http.StatusNotFound {
		t.Errorf("after 6 h: %d", w.Code)
	}
	if len(r.sessions) != 0 {
		t.Errorf("expired session kept")
	}
}

func TestSessionsBounded(t *testing.T) {
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	r := &Relay{Prefix: prefix, Now: clk.now}
	first := r.Start("https://manifest.googlevideo.com/a.m3u8")
	for i := 0; i < maxSessions; i++ {
		clk.add(time.Second)
		r.Start("https://manifest.googlevideo.com/a.m3u8")
	}
	if len(r.sessions) != maxSessions {
		t.Errorf("sessions %d", len(r.sessions))
	}
	if w := get(r, first); w.Code != http.StatusNotFound {
		t.Errorf("oldest session kept: %d", w.Code)
	}
}

func TestCORSPreflight(t *testing.T) {
	r := &Relay{Prefix: prefix}
	req := httptest.NewRequest(http.MethodOptions, prefix+"x/1.ts", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Range") {
		t.Errorf("preflight %d %v", w.Code, w.Header())
	}
}

func TestAllowYouTube(t *testing.T) {
	for u, want := range map[string]bool{
		"https://manifest.googlevideo.com/api/manifest/hls_variant/x": true,
		"https://rr3---sn-abc.googlevideo.com/videoplayback":          true,
		"https://www.youtube.com/api/timedtext":                       true,
		"http://manifest.googlevideo.com/x":                           false,
		"https://googlevideo.com.evil.example/x":                      false,
		"https://evilgooglevideo.com/x":                               false,
		"https://user@rr1.googlevideo.com/x":                          false,
		"https://127.0.0.1/x":                                         false,
	} {
		if got := AllowYouTube(mustURL(u)); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
}

func TestParseAttrs(t *testing.T) {
	l := parseAttrs(`TYPE=AUDIO,NAME="a, b",CODECS="x,y",DEFAULT=YES`)
	if len(l) != 4 || l.get("NAME") != "a, b" || l.get("CODECS") != "x,y" || l.get("DEFAULT") != "YES" {
		t.Errorf("%+v", l)
	}
	if s := l.String(); s != `TYPE=AUDIO,NAME="a, b",CODECS="x,y",DEFAULT=YES` {
		t.Errorf("round trip %s", s)
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// With H.264 variants the master keeps only those: not every TV and iPhone
// plays VP9 or AV1. Without any, the others stay.
func TestMasterOnlyH264(t *testing.T) {
	const m = `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=1000000,CODECS="avc1.4d401f,mp4a.40.2",RESOLUTION=1280x720
avc/720.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=900000,CODECS="vp09.00.31.08,mp4a.40.2",RESOLUTION=1280x720
vp9/720.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=800000,CODECS="av01.0.05M.08,mp4a.40.2",RESOLUTION=1280x720
av1/720.m3u8
`
	const noAVC = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,CODECS=\"vp09.00.31.08\",RESOLUTION=1280x720\nvp9/720.m3u8\n"
	up := newUpstream(t, map[string]string{"/m/master.m3u8": m, "/n/master.m3u8": noAVC})
	r, _ := newRelay(up)
	body := get(r, r.Start(up.URL+"/m/master.m3u8")).Body.String()
	if !strings.Contains(body, "avc1") || strings.Contains(body, "vp09") || strings.Contains(body, "av01") {
		t.Errorf("master:\n%s", body)
	}
	if body := get(r, r.Start(up.URL+"/n/master.m3u8")).Body.String(); !strings.Contains(body, "vp09") {
		t.Errorf("without H.264 the VP9 variant must stay:\n%s", body)
	}
}
