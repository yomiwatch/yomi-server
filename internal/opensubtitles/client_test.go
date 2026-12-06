package opensubtitles

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.Handler) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return New("KEY", "Yomi v1.0", WithBaseURL(s.URL), WithMinInterval(0))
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
	got, err := c.Search(context.Background(), Query{MovieHash: "ABCDEF0123456789", ParentTMDBID: 5, Season: 2, Episode: 3, Languages: []string{"NL", "en"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "episode_number=3&languages=en%2Cnl&moviehash=abcdef0123456789&parent_tmdb_id=5&season_number=2"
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
	// hash match first, then non-HI (even if MT) before HI
	if fmt.Sprint(ids) != "[22 11 44 33]" {
		t.Fatalf("order %v", ids)
	}
	if !got[0].HashMatch || got[1].Release != "plain" || got[1].Rating != 8 || got[1].Downloads != 900 {
		t.Fatalf("fields %+v", got[:2])
	}
	if _, err := c.Search(context.Background(), Query{}); err == nil {
		t.Fatal("empty query")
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
	if q.Remaining != 17 || !q.ResetAt.Equal(time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)) {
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
	}{{406, ErrQuota}, {429, ErrQuota}, {500, ErrUnavailable}, {503, ErrUnavailable}, {403, ErrUnauthorized}} {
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
