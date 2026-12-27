package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeYT is a stand-in for www.youtube.com.
type fakeYT struct {
	mu       sync.Mutex
	visitor  string                  // VISITOR_DATA in the watch page
	answer   func(key string) string // player API JSON per video
	pages    int                     // watch pages served
	players  int                     // player calls served
	visitors []string                // visitorData per player call
}

func (f *fakeYT) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/watch":
			if r.Header.Get("User-Agent") != pageUserAgent || r.Header.Get("Accept-Language") != pageLanguage {
				t.Errorf("watch headers %v", r.Header)
			}
			f.pages++
			fmt.Fprintf(w, `<html><script>ytcfg.set({"INNERTUBE_API_KEY":"x","VISITOR_DATA":%q,"X":1});</script></html>`, f.visitor)
		case r.Method == http.MethodPost && r.URL.Path == "/youtubei/v1/player":
			if r.URL.Query().Get("prettyPrint") != "false" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			h := r.Header
			if h.Get("Content-Type") != "application/json" || h.Get("User-Agent") != clientUserAgent ||
				h.Get("X-YouTube-Client-Name") != "101" || h.Get("X-YouTube-Client-Version") != "1.02" ||
				h.Get("Origin") != "https://www.youtube.com" {
				t.Errorf("player headers %v", h)
			}
			var req playerRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			c := req.Context.Client
			if c.ClientName != "VISIONOS" || c.ClientVersion != "1.02" || c.DeviceModel != "RealityDevice17,1" || c.OSName != "visionOS" {
				t.Errorf("client %+v", c)
			}
			if h.Get("X-Goog-Visitor-Id") != c.VisitorData {
				t.Errorf("visitor header %q, body %q", h.Get("X-Goog-Visitor-Id"), c.VisitorData)
			}
			f.players++
			f.visitors = append(f.visitors, c.VisitorData)
			fmt.Fprint(w, f.answer(req.VideoID))
		default:
			http.NotFound(w, r)
		}
	}
}

func okAnswer(key string) string {
	return fmt.Sprintf(`{"playabilityStatus":{"status":"OK"},"streamingData":{"hlsManifestUrl":"https://manifest.googlevideo.com/api/manifest/hls_variant/id/%s/file/index.m3u8"}}`, key)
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

func newReader(t *testing.T, f *fakeYT) (*Reader, *clock) {
	t.Helper()
	s := httptest.NewServer(f.handler(t))
	t.Cleanup(s.Close)
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	return &Reader{Client: s.Client(), Base: s.URL, Now: c.now}, c
}

func reason(err error) string {
	var ye *Error
	if errors.As(err, &ye) {
		return ye.Reason
	}
	return ""
}

func TestHLSSuccess(t *testing.T) {
	f := &fakeYT{visitor: "CgtWaXNpdG9y%3D%3D", answer: okAnswer}
	r, _ := newReader(t, f)
	u, err := r.HLS(context.Background(), "dQw4w9WgXcQ")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "/id/dQw4w9WgXcQ/") {
		t.Errorf("url %s", u)
	}
	if f.visitors[0] != "CgtWaXNpdG9y%3D%3D" {
		t.Errorf("visitor %q", f.visitors[0])
	}
}

func TestExtractVisitor(t *testing.T) {
	for page, want := range map[string]string{
		`..."VISITOR_DATA":"Cgt1234%3D%3D","GL":"US"...`:             "Cgt1234%3D%3D",
		`"VISITOR_DATA": "Cgt=="`:                                    "Cgt==",
		`{"INNERTUBE_CONTEXT":{}} no visitor here`:                   "",
		`"VISITOR_DATA":"a\"b"`:                                      `a"b`,
		`"OTHER":"x","VISITOR_DATA":"first","VISITOR_DATA":"second"`: "first",
	} {
		if got := extractVisitor([]byte(page)); got != want {
			t.Errorf("%s: got %q, want %q", page, got, want)
		}
	}
}

func TestVisitorCachedAcrossKeys(t *testing.T) {
	f := &fakeYT{visitor: "V1", answer: okAnswer}
	r, clk := newReader(t, f)
	for _, k := range []string{"aaaaaaaaaaa", "bbbbbbbbbbb", "ccccccccccc"} {
		if _, err := r.HLS(context.Background(), k); err != nil {
			t.Fatal(err)
		}
	}
	if f.pages != 1 || f.players != 3 {
		t.Errorf("pages %d players %d", f.pages, f.players)
	}
	clk.add(visitorTTL + time.Second)
	f.visitor = "V2"
	if _, err := r.HLS(context.Background(), "ddddddddddd"); err != nil {
		t.Fatal(err)
	}
	if f.pages != 2 || f.visitors[3] != "V2" {
		t.Errorf("after an hour: pages %d visitor %q", f.pages, f.visitors[3])
	}
}

func TestLoginRequiredDropsVisitor(t *testing.T) {
	login := `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`
	bad := map[string]bool{}
	f := &fakeYT{visitor: "V1"}
	f.answer = func(key string) string {
		if bad[f.visitors[len(f.visitors)-1]] {
			return login
		}
		return okAnswer(key)
	}
	r, _ := newReader(t, f)
	if _, err := r.HLS(context.Background(), "aaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}

	// The cached visitor id goes bad: one retry with a fresh one.
	bad["V1"] = true
	f.visitor = "V2"
	if _, err := r.HLS(context.Background(), "bbbbbbbbbbb"); err != nil {
		t.Fatalf("retry with a new visitor: %v", err)
	}
	if f.pages != 2 || strings.Join(f.visitors, ",") != "V1,V1,V2" {
		t.Errorf("pages %d visitors %v", f.pages, f.visitors)
	}

	// A fresh visitor id that is refused too: sign_in, not cached, visitor dropped.
	bad["V2"], bad["V3"] = true, true
	r.dropVisitor("V2")
	f.visitor = "V3"
	_, err := r.HLS(context.Background(), "ccccccccccc")
	if reason(err) != ReasonSignIn {
		t.Fatalf("err %v", err)
	}
	if r.visitor != "" {
		t.Errorf("visitor kept: %q", r.visitor)
	}
	bad["V4"] = false
	f.visitor = "V4"
	if _, err := r.HLS(context.Background(), "ccccccccccc"); err != nil {
		t.Errorf("sign_in was cached: %v", err)
	}
}

func TestFailures(t *testing.T) {
	answers := map[string]string{
		"unavailabl1": `{"playabilityStatus":{"status":"ERROR","reason":"This video is unavailable"}}`,
		"unplayable1": `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"Video unavailable"}}`,
		"agerestrict": `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age"}}`,
		"agecheck123": `{"playabilityStatus":{"status":"AGE_CHECK_REQUIRED"}}`,
		"nostream123": `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[]}}`,
	}
	want := map[string]string{
		"unavailabl1": ReasonUnavailable, "unplayable1": ReasonUnavailable,
		"agerestrict": ReasonAgeRestricted, "agecheck123": ReasonAgeRestricted,
		"nostream123": ReasonNoStream,
	}
	f := &fakeYT{visitor: "V", answer: func(k string) string { return answers[k] }}
	r, _ := newReader(t, f)
	for k, w := range want {
		_, err := r.HLS(context.Background(), k)
		if reason(err) != w {
			t.Errorf("%s: %v, want %s", k, err, w)
		}
	}
	if r.visitor != "V" {
		t.Errorf("age restriction dropped the visitor id")
	}
}

func TestRefusedAndNetwork(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	r := &Reader{Client: s.Client(), Base: s.URL}
	if _, err := r.HLS(context.Background(), "aaaaaaaaaaa"); reason(err) != ReasonRefused {
		t.Errorf("429: %v", err)
	}
	s.Close()
	r = &Reader{Client: s.Client(), Base: s.URL}
	if _, err := r.HLS(context.Background(), "aaaaaaaaaaa"); reason(err) != ReasonNetwork {
		t.Errorf("closed: %v", err)
	}
	if len(r.cache) != 0 {
		t.Errorf("network error cached")
	}
}

func TestBadKey(t *testing.T) {
	f := &fakeYT{visitor: "V", answer: okAnswer}
	r, _ := newReader(t, f)
	for _, k := range []string{"", "short", "has space11", "../../etc", "aaaaaaaaaaaaaaaaaaaaa", "a?b=cdefgh"} {
		if _, err := r.HLS(context.Background(), k); reason(err) != ReasonBadKey {
			t.Errorf("%q: %v", k, err)
		}
	}
	if f.pages+f.players != 0 {
		t.Errorf("bad keys reached YouTube")
	}
}

func TestCaching(t *testing.T) {
	gone := `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`
	f := &fakeYT{visitor: "V", answer: func(k string) string {
		if k == "gonegonegon" {
			return gone
		}
		return okAnswer(k)
	}}
	r, clk := newReader(t, f)
	ctx := context.Background()
	hls := func(k string) error { _, err := r.HLS(ctx, k); return err }

	_ = hls("aaaaaaaaaaa")
	_ = hls("aaaaaaaaaaa")
	if f.players != 1 {
		t.Errorf("success not cached: %d calls", f.players)
	}
	_ = hls("gonegonegon")
	if err := hls("gonegonegon"); reason(err) != ReasonUnavailable || f.players != 2 {
		t.Errorf("failure not cached: %v, %d calls", err, f.players)
	}

	clk.add(failTTL + time.Second)
	_ = hls("gonegonegon")
	_ = hls("aaaaaaaaaaa")
	if f.players != 3 {
		t.Errorf("after 30 min: %d calls, want 3 (failure again, success cached)", f.players)
	}
	clk.add(okTTL)
	_ = hls("aaaaaaaaaaa")
	if f.players != 4 {
		t.Errorf("after 4 h: %d calls, want 4", f.players)
	}
}

func TestCacheFollowsExpire(t *testing.T) {
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	exp := clk.t.Add(time.Hour).Unix()
	f := &fakeYT{visitor: "V", answer: func(k string) string {
		return fmt.Sprintf(`{"playabilityStatus":{"status":"OK"},"streamingData":{"hlsManifestUrl":"https://manifest.googlevideo.com/api/manifest/hls_variant/expire/%d/id/%s/file/index.m3u8"}}`, exp, k)
	}}
	s := httptest.NewServer(f.handler(t))
	defer s.Close()
	r := &Reader{Client: s.Client(), Base: s.URL, Now: clk.now}
	_, _ = r.HLS(context.Background(), "aaaaaaaaaaa")
	clk.add(49 * time.Minute)
	_, _ = r.HLS(context.Background(), "aaaaaaaaaaa")
	if f.players != 1 {
		t.Errorf("cached too short")
	}
	clk.add(2 * time.Minute)
	_, _ = r.HLS(context.Background(), "aaaaaaaaaaa")
	if f.players != 2 {
		t.Errorf("used past expire-10min")
	}

	if e, ok := manifestExpiry("https://x.googlevideo.com/p?expire=1700000000&ip=1"); !ok || e.Unix() != 1700000000 {
		t.Errorf("query expire: %v %v", e, ok)
	}
}

func TestCacheBounded(t *testing.T) {
	r := &Reader{}
	for i := 0; i < maxCache+50; i++ {
		r.store(fmt.Sprintf("key%08d", i), cached{url: "u"}, time.Hour)
	}
	if len(r.cache) != maxCache {
		t.Errorf("cache size %d", len(r.cache))
	}
}
