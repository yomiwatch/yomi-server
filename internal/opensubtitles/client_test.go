package opensubtitles

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.Handler) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return fast(New("KEY", "Yomi v1.0", WithBaseURL(s.URL), WithMinInterval(0)))
}

func fast(c *Client) *Client {
	c.loginGap = 0
	c.retryDef = time.Millisecond
	return c
}

func decode(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

func genBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

func TestMovieHashKnownAnswers(t *testing.T) {
	for n, want := range map[int]string{200000: "e6a76524e3a3495e", 65536: "17d7955512d16c4e", 65537: "36f7b67533f28e70"} {
		p := filepath.Join(t.TempDir(), "v")
		os.WriteFile(p, genBytes(n), 0o644)
		if got, err := MovieHash(p); err != nil || got != want {
			t.Errorf("%d: got %q %v want %s", n, got, err, want)
		}
	}
	p := filepath.Join(t.TempDir(), "v")
	os.WriteFile(p, genBytes(65535), 0o644)
	if _, err := MovieHash(p); err == nil {
		t.Error("64 KiB - 1 must fail")
	}
}

func TestMovieHash(t *testing.T) {
	size := 200000
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i * 7)
	}
	p := filepath.Join(t.TempDir(), "v.mkv")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	want := uint64(size)
	for _, r := range [][2]int{{0, 65536}, {size - 65536, size}} {
		for i := r[0]; i < r[1]; i += 8 {
			want += binary.LittleEndian.Uint64(data[i:])
		}
	}
	got, err := MovieHash(p)
	if err != nil || got != fmt.Sprintf("%016x", want) || len(got) != 16 {
		t.Fatalf("got %q %v want %016x", got, err, want)
	}
	small := filepath.Join(t.TempDir(), "s")
	os.WriteFile(small, []byte("x"), 0o644)
	if _, err := MovieHash(small); err == nil {
		t.Fatal("small file must fail")
	}
}

const searchJSON = `{"total_count":4,"data":[
{"id":"1","type":"subtitle","attributes":{"language":"nl","download_count":900,"hearing_impaired":false,"machine_translated":false,"from_trusted":true,"ratings":8,"release":"plain","files":[{"file_id":11,"file_name":"a.srt"}]}},
{"id":"2","type":"subtitle","attributes":{"language":"nl","download_count":10,"hearing_impaired":false,"machine_translated":false,"from_trusted":false,"ratings":5,"moviehash_match":true,"release":"hash","files":[{"file_id":22}]}},
{"id":"3","type":"subtitle","attributes":{"language":"nl","download_count":5000,"hearing_impaired":true,"machine_translated":false,"from_trusted":true,"files":[{"file_id":33}]}},
{"id":"4","type":"subtitle","attributes":{"language":"nl","download_count":9000,"machine_translated":true,"files":[{"file_id":44}]}},
{"id":"5","type":"subtitle","attributes":{"language":"nl","files":[]}}]}`

func TestSearchQueryAndRanking(t *testing.T) {
	var gotQuery, gotKey, gotUA, gotAuth string
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery, gotKey, gotUA, gotAuth = r.URL.RawQuery, r.Header.Get("Api-Key"), r.Header.Get("User-Agent"), r.Header.Get("Authorization")
		w.Write([]byte(searchJSON))
	}))
	got, err := c.Search(context.Background(), Query{MovieHash: "ABCDEF0123456789", TMDBID: 9, Languages: []string{"NL", "en"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "languages=en%2Cnl&moviehash=abcdef0123456789"
	if gotQuery != want {
		t.Fatalf("query %q want %q", gotQuery, want)
	}
	if gotKey != "KEY" || gotUA != "Yomi v1.0" || gotAuth != "" {
		t.Fatalf("headers %q %q %q", gotKey, gotUA, gotAuth)
	}
	var ids []int64
	for _, c := range got {
		ids = append(ids, c.FileID)
	}
	// hash match first, then non-MT before MT, non-HI before HI
	if fmt.Sprint(ids) != "[22 11 33 44]" {
		t.Fatalf("order %v", ids)
	}
	if !got[0].HashMatch || got[1].Release != "plain" || got[1].Rating != 8 || got[1].Downloads != 900 {
		t.Fatalf("fields %+v", got[:2])
	}
	if _, err := c.Search(context.Background(), Query{}); err == nil {
		t.Fatal("empty query")
	}
}

func TestSearchEpisodeQueryAndExclusive(t *testing.T) {
	var q string
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.RawQuery
		w.Write([]byte(`{"data":[]}`))
	}))
	c.Search(context.Background(), Query{ParentTMDBID: 5, Season: 2, Episode: 3, Languages: []string{"nl"}})
	if q != "episode_number=3&languages=nl&parent_tmdb_id=5&season_number=2" {
		t.Fatal(q)
	}
	if _, err := c.Search(context.Background(), Query{TMDBID: 1, ParentTMDBID: 2}); err == nil {
		t.Fatal("want error")
	}
	if _, err := c.Search(context.Background(), Query{Languages: []string{"nl"}}); err == nil {
		t.Fatal("languages only is empty")
	}
}

func TestSearchMovieQuery(t *testing.T) {
	var q string
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.RawQuery
		w.Write([]byte(`{"data":[]}`))
	}))
	c.Search(context.Background(), Query{TMDBID: 603, Languages: []string{"nl"}})
	if q != "languages=nl&tmdb_id=603" {
		t.Fatal(q)
	}
}

func TestDownloadFollowsLinkAndParsesQuota(t *testing.T) {
	var linkAuth, linkKey string
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var b struct {
			FileID int64 `json:"file_id"`
		}
		if err := jsonDecode(r, &b); err != nil || b.FileID != 22 {
			t.Errorf("body %v %+v", err, b)
		}
		fmt.Fprintf(w, `{"link":"%s/files/x.srt","file_name":"x.srt","requests":3,"remaining":17,"message":"ok","reset_time":"23 hours","reset_time_utc":"2026-12-07T01:02:03.000Z"}`, srv.URL)
	})
	mux.HandleFunc("/files/x.srt", func(w http.ResponseWriter, r *http.Request) {
		linkAuth, linkKey = r.Header.Get("Authorization"), r.Header.Get("Api-Key")
		w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n"))
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	c := New("KEY", "Yomi v1.0", WithBaseURL(srv.URL), WithMinInterval(0))
	data, q, err := c.Download(context.Background(), 22)
	if err != nil || string(data) != "1\n00:00:01,000 --> 00:00:02,000\nhi\n" {
		t.Fatalf("%q %v", data, err)
	}
	if q.Remaining != 17 || !q.Counted || !q.ResetAt.Equal(time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("quota %+v", q)
	}
	if linkAuth != "" || linkKey != "" {
		t.Fatal("credentials sent to the download link")
	}
}

func TestDownloadQuotaAndErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{{406, ErrQuota}, {500, ErrUnavailable}, {503, ErrUnavailable}, {403, ErrUnauthorized}} {
		c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			w.Write([]byte(`{"remaining":0,"reset_time_utc":"2026-12-07T00:00:00Z"}`))
		}))
		_, q, err := c.Download(context.Background(), 1)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%d: %v", tc.status, err)
		}
		if tc.want == ErrQuota && q.ResetAt.IsZero() {
			t.Fatalf("%d: no reset time", tc.status)
		}
	}
}

// A link that fails after /download answered: the download counted, the
// quota says so.
func TestDownloadLinkFailureCountsTheDownload(t *testing.T) {
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"link":"%s/files/x.srt","remaining":4}`, srv.URL)
	})
	mux.HandleFunc("/files/x.srt", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) })
	srv = httptest.NewServer(mux)
	defer srv.Close()
	c := New("KEY", "Yomi v1.0", WithBaseURL(srv.URL), WithMinInterval(0))
	_, q, err := c.Download(context.Background(), 22)
	if !errors.Is(err, ErrUnavailable) || !q.Counted || q.Remaining != 4 {
		t.Fatalf("%+v %v", q, err)
	}
	// A refused /download did not count.
	c = newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	if _, q, _ := c.Download(context.Background(), 1); q.Counted {
		t.Fatalf("%+v", q)
	}
}

func jsonDecode(r *http.Request, v any) error { return decode(r.Body, v) }

func TestReloginOnce(t *testing.T) {
	var logins, searches int32
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			n := atomic.AddInt32(&logins, 1)
			fmt.Fprintf(w, `{"token":"tok%d","status":200}`, n)
		case "/subtitles":
			atomic.AddInt32(&searches, 1)
			if r.Header.Get("Authorization") != "Bearer tok2" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"data":[]}`))
		}
	}))
	if err := c.Login(context.Background(), "u", "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Search(context.Background(), Query{TMDBID: 1}); err != nil {
		t.Fatal(err)
	}
	if logins != 2 || searches != 2 {
		t.Fatalf("logins %d searches %d", logins, searches)
	}
}

func TestStill401AfterRelogin(t *testing.T) {
	var searches int32
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			w.Write([]byte(`{"token":"t"}`))
			return
		}
		atomic.AddInt32(&searches, 1)
		w.WriteHeader(401)
	}))
	c.Login(context.Background(), "u", "p")
	_, err := c.Search(context.Background(), Query{TMDBID: 1})
	if !errors.Is(err, ErrUnauthorized) || searches != 2 {
		t.Fatalf("%v %d", err, searches)
	}
}

func TestLoginFailureAndNoCredentials(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	if err := c.Login(context.Background(), "u", "bad"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := c.Search(context.Background(), Query{TMDBID: 1}); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
}

func TestSearch5xxAndNetwork(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	if _, err := c.Search(context.Background(), Query{TMDBID: 1}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	dead := New("K", "ua", WithBaseURL("http://127.0.0.1:1"), WithMinInterval(0))
	if _, err := dead.Search(context.Background(), Query{TMDBID: 1}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestRateLimit(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) }))
	c.interval = 40 * time.Millisecond
	start := time.Now()
	for i := 0; i < 4; i++ {
		c.Search(context.Background(), Query{TMDBID: 1})
	}
	if time.Since(start) < 110*time.Millisecond {
		t.Fatal("not rate limited")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Search(ctx, Query{TMDBID: 1}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRetry429(t *testing.T) {
	var n int32
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) <= 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	if _, err := c.Search(context.Background(), Query{TMDBID: 1}); err != nil || n != 3 {
		t.Fatalf("%v %d", err, n)
	}
}

func TestRetry429GivesUp(t *testing.T) {
	var n int32
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(429)
	}))
	_, err := c.Search(context.Background(), Query{TMDBID: 1})
	if !errors.Is(err, ErrUnavailable) || n != 4 {
		t.Fatalf("%v %d", err, n)
	}
	n = 0
	_, _, err = c.Download(context.Background(), 1)
	if !errors.Is(err, ErrUnavailable) || n != 4 {
		t.Fatalf("download %v %d", err, n)
	}
}

func TestRetry429QuotaBodyNotRetried(t *testing.T) {
	var n int32
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(429)
		w.Write([]byte(`{"remaining":0,"reset_time_utc":"2026-12-07T00:00:00Z"}`))
	}))
	_, q, err := c.Download(context.Background(), 1)
	if !errors.Is(err, ErrQuota) || n != 1 || q.ResetAt.IsZero() {
		t.Fatalf("%v %d %+v", err, n, q)
	}
}

func TestRetry429HonoursContext(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(429)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Search(ctx, Query{TMDBID: 1}); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatal(err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{{"", 2 * time.Second}, {"3", 3 * time.Second}, {"9999", 30 * time.Second}, {"junk", 2 * time.Second},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second}, {now.Add(-time.Hour).Format(http.TimeFormat), 0}} {
		if got := parseRetryAfter(tc.in, 2*time.Second, now); got != tc.want {
			t.Errorf("%q: %v want %v", tc.in, got, tc.want)
		}
	}
}

func TestSearch406IsNotQuota(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(406) }))
	_, err := c.Search(context.Background(), Query{TMDBID: 1})
	if err == nil || errors.Is(err, ErrQuota) {
		t.Fatal(err)
	}
}

func downloadServer(t *testing.T, apiBody string, file func(w http.ResponseWriter)) *Client {
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, apiBody, srv.URL)
	})
	mux.HandleFunc("/f", func(w http.ResponseWriter, r *http.Request) { file(w) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return fast(New("K", "ua", WithBaseURL(srv.URL), WithMinInterval(0)))
}

func TestDownloadRemainingZeroStillDelivers(t *testing.T) {
	c := downloadServer(t, `{"link":"%s/f","remaining":0,"reset_time_utc":"2026-12-07T00:00:00Z"}`,
		func(w http.ResponseWriter) { w.Write([]byte("data")) })
	data, q, err := c.Download(context.Background(), 1)
	if err != nil || string(data) != "data" || q.Remaining != 0 || q.ResetAt.IsZero() {
		t.Fatalf("%q %+v %v", data, q, err)
	}
}

func TestDownloadOversize(t *testing.T) {
	big := strings.Repeat("x", maxSubtitleSize+1)
	for _, chunked := range []bool{false, true} {
		c := downloadServer(t, `{"link":"%s/f","remaining":3}`, func(w http.ResponseWriter) {
			if chunked {
				w.(http.Flusher).Flush()
			}
			io.WriteString(w, big)
		})
		if _, _, err := c.Download(context.Background(), 1); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("chunked=%v: %v", chunked, err)
		}
	}
	ok := downloadServer(t, `{"link":"%s/f","remaining":3}`, func(w http.ResponseWriter) { io.WriteString(w, big[:maxSubtitleSize]) })
	if d, _, err := ok.Download(context.Background(), 1); err != nil || len(d) != maxSubtitleSize {
		t.Fatal(err)
	}
}

func TestOversizeAPIBody(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat(" ", maxAPIBody+1))
	}))
	if _, err := c.Search(context.Background(), Query{TMDBID: 1}); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestDownloadLinkMustBeHTTPS(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"link":"http://secret.example/f?token=abc","remaining":1}`)
	}))
	defer s.Close()
	// Production-style client: base not fixed by WithBaseURL, so http links are refused.
	c := fast(New("K", "ua"))
	c.base = s.URL
	_, _, err := c.Download(context.Background(), 1)
	if err == nil || strings.Contains(err.Error(), "secret.example") || strings.Contains(err.Error(), "token") {
		t.Fatal(err)
	}
}

func TestConcurrentReloginSingleFlight(t *testing.T) {
	var logins int32
	var cur atomic.Value
	cur.Store("")
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Header.Get("Authorization") != "" {
				t.Error("login sent a bearer token")
			}
			n := atomic.AddInt32(&logins, 1)
			tok := fmt.Sprintf("tok%d", n)
			cur.Store(tok)
			fmt.Fprintf(w, `{"token":%q}`, tok)
		default:
			time.Sleep(20 * time.Millisecond)
			if r.Header.Get("Authorization") != "Bearer "+cur.Load().(string) || r.Header.Get("Authorization") == "Bearer tok1" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"data":[]}`))
		}
	}))
	if err := c.Login(context.Background(), "u", "p"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Search(context.Background(), Query{TMDBID: 1}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if logins != 2 {
		t.Fatalf("logins %d (1 initial + 1 re-login)", logins)
	}
}

func TestLoginBaseURL(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"api.opensubtitles.com", "https://api.opensubtitles.com/api/v1"},
		{"vip-api.opensubtitles.com", "https://vip-api.opensubtitles.com/api/v1"},
		{"https://vip-api.opensubtitles.com", "https://vip-api.opensubtitles.com/api/v1"},
		{"opensubtitles.com", "https://opensubtitles.com/api/v1"},
		{"evil.com", ""},
		{"opensubtitles.com.evil.com", ""},
		{"notopensubtitles.com", ""},
		{"http://api.opensubtitles.com", ""},
		{"https://user@api.opensubtitles.com", ""},
		{"api.opensubtitles.com:8080", ""},
		{"https://api.opensubtitles.com/evil", ""},
		{"", ""},
	} {
		got, ok := apiBase(tc.in)
		if (tc.want == "") == ok || got != tc.want {
			t.Errorf("%q: %q %v", tc.in, got, ok)
		}
	}
}

func TestLoginAppliesBaseURLUnlessFixed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"token":"t","base_url":"vip-api.opensubtitles.com"}`)
	}))
	defer s.Close()
	fixed := fast(New("K", "ua", WithBaseURL(s.URL)))
	if err := fixed.Login(context.Background(), "u", "p"); err != nil || fixed.base != s.URL {
		t.Fatal(err, fixed.base)
	}
	free := fast(New("K", "ua"))
	free.base = s.URL // reach the test server, then let the login move it
	if err := free.Login(context.Background(), "u", "p"); err != nil || free.base != "https://vip-api.opensubtitles.com/api/v1" {
		t.Fatal(err, free.base)
	}
}

func TestLoginSpacing(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"token":"t"}`) }))
	c.loginGap = 60 * time.Millisecond
	start := time.Now()
	c.Login(context.Background(), "u", "p")
	c.Login(context.Background(), "u", "p")
	if time.Since(start) < 55*time.Millisecond {
		t.Fatal("logins not spaced")
	}
}

func TestUserInfo(t *testing.T) {
	c := newTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			fmt.Fprint(w, `{"token":"T"}`)
		case "/infos/user":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer T" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"data":{"allowed_downloads":20,"remaining_downloads":17,"level":"Sub leecher"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	if _, err := c.UserInfo(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("without login: %v", err)
	}
	if err := c.Login(context.Background(), "u", "p"); err != nil {
		t.Fatal(err)
	}
	q, err := c.UserInfo(context.Background())
	if err != nil || q.Remaining != 17 {
		t.Fatalf("got %+v %v", q, err)
	}
}
