package theintrodb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return New("Yomi v1.0", WithBaseURL(s.URL), WithPacing(0))
}

func ip(n int) *int { return &n }

var ep = Query{TMDBID: 1396, Season: ip(1), Episode: ip(1), DurationS: 2820}

func TestLookupEpisode(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/media" || q.Get("tmdb_id") != "1396" || q.Get("season") != "1" || q.Get("episode") != "1" ||
			q.Get("duration_ms") != "2820000" || q.Get("details") != "true" {
			t.Errorf("url %s", r.URL)
		}
		if r.Header.Get("User-Agent") != "Yomi v1.0" || r.Header.Get("Authorization") != "" {
			t.Errorf("headers %v", r.Header)
		}
		w.Write([]byte(`{"tvdb_id":1,"type":"tv","group_duration_ms":2821000,
			"intro":[{"start_ms":null,"end_ms":23000,"confidence":0.9,"submission_count":5}],
			"credits":[{"start_ms":2700000,"end_ms":null,"confidence":0.9,"submission_count":5}]}`))
	})
	res, err := c.Lookup(context.Background(), "", ep)
	if err != nil || res.Status != "found" || len(res.Segments) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	in, cr := res.Segments[0], res.Segments[1]
	if in.Kind != "intro" || in.StartS != 0 || in.EndS == nil || *in.EndS != 23 || !in.Certain || in.Source != "theintrodb" {
		t.Errorf("intro %+v", in)
	}
	if cr.Kind != "credits" || cr.StartS != 2700 || cr.EndS != nil || !cr.Certain {
		t.Errorf("credits %+v", cr)
	}
}

func TestLookupMovieHasNoSeason(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("season") || r.URL.Query().Has("episode") {
			t.Errorf("url %s", r.URL)
		}
		w.Write([]byte(`{"type":"movie","group_duration_ms":2820000}`))
	})
	if _, err := c.Lookup(context.Background(), "", Query{TMDBID: 5, DurationS: 2820}); err != nil {
		t.Fatal(err)
	}
}

func TestLookupBearer(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer KEY" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"group_duration_ms":2820000}`))
	})
	if _, err := c.Lookup(context.Background(), "KEY", ep); err != nil {
		t.Fatal(err)
	}
}

func body(group string, conf string, n string) string {
	return `{"group_duration_ms":` + group + `,"intro":[{"start_ms":0,"end_ms":30000,"confidence":` + conf + `,"submission_count":` + n + `}]}`
}

func serve(s string, code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code); w.Write([]byte(s)) }
}

func TestLookupRejectsOtherRelease(t *testing.T) {
	res, err := newTest(t, serve(body("2851000", "0.9", "5"), 200)).Lookup(context.Background(), "", ep)
	if err != nil || res.Status != "not_found" || len(res.Segments) != 0 {
		t.Errorf("31s: %+v %v", res, err)
	}
	res, err = newTest(t, serve(body("2830000", "0.9", "5"), 200)).Lookup(context.Background(), "", ep)
	if err != nil || res.Status != "found" || len(res.Segments) != 1 || res.Segments[0].Certain {
		t.Errorf("10s: %+v %v", res, err)
	}
}

func TestLookupNotCertain(t *testing.T) {
	for _, b := range []string{body("2820000", "0.7", "5"), body("2820000", "0.9", "2")} {
		res, _ := newTest(t, serve(b, 200)).Lookup(context.Background(), "", ep)
		if len(res.Segments) != 1 || res.Segments[0].Certain {
			t.Errorf("%s: %+v", b, res)
		}
	}
}

// A release that cannot be compared (no group_duration_ms, or a file of
// unknown duration) is not used.
func TestLookupCannotCompare(t *testing.T) {
	res, err := newTest(t, serve(`{"intro":[{"start_ms":0,"end_ms":30000,"confidence":0.9,"submission_count":5}]}`, 200)).Lookup(context.Background(), "", ep)
	if err != nil || res.Status != "not_found" || len(res.Segments) != 0 {
		t.Errorf("no group duration: %+v %v", res, err)
	}
	unknown := ep
	unknown.DurationS = 0
	res, err = newTest(t, serve(body("2820000", "0.9", "5"), 200)).Lookup(context.Background(), "", unknown)
	if err != nil || res.Status != "not_found" || len(res.Segments) != 0 {
		t.Errorf("no file duration: %+v %v", res, err)
	}
}

func TestLookupFallbackEpisodes(t *testing.T) {
	res, err := newTest(t, serve(`{"episodes":[{"season":1,"episode":2}]}`, 200)).Lookup(context.Background(), "", ep)
	if err != nil || res.Status != "not_found" {
		t.Errorf("%+v %v", res, err)
	}
}

func TestLookupNotFoundCodes(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want string
	}{
		{404, `{"error":"x","code":"no_submissions"}`, "not_found"},
		{404, `{"error":"x","code":"episode_not_found"}`, "gone"},
		{404, `{"error":"x","code":"media_not_found"}`, "gone"},
		{422, `{"error":"x"}`, "gone"},
		{400, `{"error":"x"}`, "gone"},
	} {
		res, err := newTest(t, serve(tc.body, tc.code)).Lookup(context.Background(), "", ep)
		if err != nil || res.Status != tc.want {
			t.Errorf("%d %s: %+v %v", tc.code, tc.body, res, err)
		}
	}
}

func TestLookupErrors(t *testing.T) {
	for _, code := range []int{401, 403} {
		if _, err := newTest(t, serve(`{}`, code)).Lookup(context.Background(), "K", ep); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%d: %v", code, err)
		}
	}
	if _, err := newTest(t, serve(`oops`, 503)).Lookup(context.Background(), "", ep); !errors.Is(err, ErrUnavailable) {
		t.Errorf("503: %v", err)
	}
	if _, err := newTest(t, serve(`not json`, 200)).Lookup(context.Background(), "", ep); !errors.Is(err, ErrUnavailable) {
		t.Errorf("junk: %v", err)
	}
}

func TestLookupLimits(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	h := func(hdr, val, body string) *Client {
		c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(hdr, val)
			w.WriteHeader(429)
			w.Write([]byte(body))
		})
		c.now = func() time.Time { return now }
		return c
	}
	var le *LimitError
	_, err := h("X-UsageLimit-Reset", "3600", `{"code":"usage_limit_exceeded"}`).Lookup(context.Background(), "", ep)
	if !errors.As(err, &le) || !le.Daily || !le.Until.Equal(now.Add(time.Hour)) {
		t.Errorf("daily: %v", err)
	}
	_, err = h("X-RateLimit-Reset", "5", `{"error":"slow"}`).Lookup(context.Background(), "", ep)
	if !errors.As(err, &le) || le.Daily || !le.Until.Equal(now.Add(5*time.Second)) {
		t.Errorf("window: %v", err)
	}
	// Without the header: retry_after of the body, a text like "8.4 hours".
	for _, tc := range []struct {
		retry string
		want  time.Duration
	}{{"8.4 hours", 8*time.Hour + 24*time.Minute}, {"30 minutes", 30 * time.Minute}, {"1 hour", time.Hour},
		{"45 seconds", 45 * time.Second}, {"soon", defaultDailyWait}} {
		_, err = h("X-Other", "1", `{"code":"usage_limit_exceeded","retry_after":"`+tc.retry+`"}`).Lookup(context.Background(), "", ep)
		if !errors.As(err, &le) || !le.Daily || !le.Until.Equal(now.Add(tc.want)) {
			t.Errorf("retry_after %q: %v, want until %v", tc.retry, err, now.Add(tc.want))
		}
	}
}

func TestLookupDropsAbsent(t *testing.T) {
	b := `{"group_duration_ms":2820000,
		"intro":[{"start_ms":0,"end_ms":0,"confidence":0.9,"submission_count":5}],
		"recap":[{"start_ms":5000,"end_ms":4000,"confidence":0.9,"submission_count":5}],
		"credits":[{"start_ms":2700000,"end_ms":0}],
		"preview":[{"start_ms":2700000,"end_ms":null,"confidence":0.9,"submission_count":5}]}`
	res, _ := newTest(t, serve(b, 200)).Lookup(context.Background(), "", ep)
	if len(res.Segments) != 1 || res.Segments[0].Kind != "preview" {
		t.Errorf("%+v", res)
	}
	// intro with end null is dropped
	res, _ = newTest(t, serve(`{"group_duration_ms":2820000,"intro":[{"start_ms":0,"end_ms":null}]}`, 200)).Lookup(context.Background(), "", ep)
	if len(res.Segments) != 0 {
		t.Errorf("%+v", res)
	}
}

func TestTest(t *testing.T) {
	if err := newTest(t, serve(`{}`, 401)).Test(context.Background(), "K"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("%v", err)
	}
	if err := newTest(t, serve(`{"error":"x","code":"no_submissions"}`, 404)).Test(context.Background(), "K"); err != nil {
		t.Errorf("%v", err)
	}
}

func TestPacing(t *testing.T) {
	s := httptest.NewServer(serve(`{}`, 200))
	t.Cleanup(s.Close)
	c := New("UA", WithBaseURL(s.URL), WithPacing(80*time.Millisecond))
	start := time.Now()
	c.Lookup(context.Background(), "", ep)
	c.Lookup(context.Background(), "", ep)
	if time.Since(start) < 70*time.Millisecond {
		t.Errorf("not paced: %v", time.Since(start))
	}
}
