// Package theintrodb is a small client for TheIntroDB API v4
// (https://api.theintrodb.org/v4): crowd-sourced intro, recap, credits and
// preview timestamps per episode or movie. It never logs the API key.
package theintrodb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/segments"
)

const (
	DefaultBaseURL = "https://api.theintrodb.org/v4"

	anonInterval = 400 * time.Millisecond
	keyInterval  = 100 * time.Millisecond
	httpTimeout  = 30 * time.Second
	maxBody      = 1 << 20

	// A result is used only when its release length is this close to the file.
	maxReleaseDiffS = 30.0
	// A segment is certain when the release is this close and enough people agree.
	certainDiffS       = 5.0
	certainConfidence  = 0.8
	certainSubmissions = 3

	defaultWindowWait = 10 * time.Second
	defaultDailyWait  = time.Hour

	// Test looks up a well-known episode (Breaking Bad S01E01).
	testTMDBID = 1396
)

var (
	// ErrUnauthorized means the API key was refused (HTTP 401 or 403).
	ErrUnauthorized = errors.New("theintrodb: unauthorized")
	// ErrUnavailable means a network failure, a 5xx or an unreadable answer; try later.
	ErrUnavailable = errors.New("theintrodb: service unavailable")
)

// LimitError is a 429. Until is when requests may resume; Daily is the
// daily usage limit rather than the 10 second window.
type LimitError struct {
	Until time.Time
	Daily bool
}

func (e *LimitError) Error() string {
	kind := "rate limit"
	if e.Daily {
		kind = "daily limit"
	}
	return fmt.Sprintf("theintrodb: %s reached until %s", kind, e.Until.Format(time.RFC3339))
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API base URL (tests).
func WithBaseURL(u string) Option { return func(c *Client) { c.base = strings.TrimRight(u, "/") } }

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.hc = h } }

// WithPacing sets the minimum time between two requests, for both anonymous
// and keyed use. 0 disables pacing.
func WithPacing(d time.Duration) Option { return func(c *Client) { c.pacing = &d } }

// Client talks to TheIntroDB. It is safe for concurrent use.
type Client struct {
	ua     string
	base   string
	hc     *http.Client
	pacing *time.Duration
	now    func() time.Time

	mu   sync.Mutex
	last time.Time
}

// New returns a client sending the given User-Agent ("Yomi v1.2").
func New(userAgent string, opts ...Option) *Client {
	c := &Client{ua: userAgent, base: DefaultBaseURL, hc: &http.Client{Timeout: httpTimeout}, now: time.Now}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Query identifies a lookup. Season and Episode are set for TV, both or neither.
// DurationS is the file length (0 = unknown: nothing found is used).
type Query struct {
	TMDBID          int64
	Season, Episode *int
	DurationS       float64
}

// Result of a lookup. Status is "found", "not_found" or "gone" (the episode
// or title is not known to TheIntroDB, or the request was refused as invalid).
type Result struct {
	Segments []segments.Segment
	Status   string
}

type entry struct {
	StartMs         *float64 `json:"start_ms"`
	EndMs           *float64 `json:"end_ms"`
	Confidence      *float64 `json:"confidence"`
	SubmissionCount *int     `json:"submission_count"`
}

type mediaReply struct {
	GroupDurationMs *float64        `json:"group_duration_ms"`
	Intro           []entry         `json:"intro"`
	Recap           []entry         `json:"recap"`
	Credits         []entry         `json:"credits"`
	Preview         []entry         `json:"preview"`
	Episodes        json.RawMessage `json:"episodes"`
}

type errReply struct {
	Code string `json:"code"`
	// RetryAfter is a text like "8.4 hours" (see retryAfter).
	RetryAfter string `json:"retry_after"`
}

// retryAfter reads a retry_after text: a number and hours, minutes or
// seconds ("8.4 hours", "1 minute"); false when it is not one.
func retryAfter(s string) (time.Duration, bool) {
	num, unit, ok := strings.Cut(strings.TrimSpace(s), " ")
	n, err := strconv.ParseFloat(num, 64)
	if !ok || err != nil || n < 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, false
	}
	var u time.Duration
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(unit)), "s") {
	case "hour":
		u = time.Hour
	case "minute":
		u = time.Minute
	case "second":
		u = time.Second
	default:
		return 0, false
	}
	return time.Duration(n * float64(u)), true
}

func (c *Client) wait(ctx context.Context, apiKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gap := anonInterval
	if apiKey != "" {
		gap = keyInterval
	}
	if c.pacing != nil {
		gap = *c.pacing
	}
	c.mu.Lock()
	now := time.Now()
	at := c.last.Add(gap)
	if at.Before(now) {
		at = now
	}
	c.last = at
	c.mu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// Lookup asks for the segments of an episode or movie.
func (c *Client) Lookup(ctx context.Context, apiKey string, q Query) (Result, error) {
	if err := c.wait(ctx, apiKey); err != nil {
		return Result{}, err
	}
	v := url.Values{"tmdb_id": {strconv.FormatInt(q.TMDBID, 10)}, "details": {"true"}}
	if q.Season != nil && q.Episode != nil {
		v.Set("season", strconv.Itoa(*q.Season))
		v.Set("episode", strconv.Itoa(*q.Episode))
	}
	if q.DurationS > 0 {
		v.Set("duration_ms", strconv.FormatInt(int64(math.Round(q.DurationS*1000)), 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/media?"+v.Encode(), nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, fmt.Errorf("%w: request failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(b) > maxBody {
		return Result{}, fmt.Errorf("%w: unreadable answer", ErrUnavailable)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return c.parse(b, q)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Result{}, ErrUnauthorized
	case resp.StatusCode == http.StatusTooManyRequests:
		return Result{}, c.limit(resp.Header, b)
	case resp.StatusCode == http.StatusNotFound:
		var e errReply
		_ = json.Unmarshal(b, &e)
		if e.Code == "episode_not_found" || e.Code == "media_not_found" {
			return Result{Status: "gone"}, nil
		}
		return Result{Status: "not_found"}, nil
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		return Result{Status: "gone"}, nil
	}
	return Result{}, fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
}

// Test makes one known lookup: nil when the key (or no key) is accepted.
func (c *Client) Test(ctx context.Context, apiKey string) error {
	one := 1
	_, err := c.Lookup(ctx, apiKey, Query{TMDBID: testTMDBID, Season: &one, Episode: &one})
	return err
}

func (c *Client) limit(h http.Header, body []byte) error {
	var e errReply
	_ = json.Unmarshal(body, &e)
	daily := e.Code == "usage_limit_exceeded" || h.Get("X-UsageLimit-Reset") != ""
	hdr, wait := "X-RateLimit-Reset", defaultWindowWait
	if daily {
		hdr, wait = "X-UsageLimit-Reset", defaultDailyWait
	}
	if n, err := strconv.ParseFloat(strings.TrimSpace(h.Get(hdr)), 64); err == nil && n >= 0 {
		wait = time.Duration(n * float64(time.Second))
	} else if d, ok := retryAfter(e.RetryAfter); ok {
		wait = d
	}
	return &LimitError{Until: c.now().Add(wait), Daily: daily}
}

func (c *Client) parse(b []byte, q Query) (Result, error) {
	var m mediaReply
	if err := json.Unmarshal(b, &m); err != nil {
		return Result{}, fmt.Errorf("%w: bad answer", ErrUnavailable)
	}
	if len(m.Episodes) > 0 && string(m.Episodes) != "null" {
		return Result{Status: "not_found"}, nil // their fallback: no data for this episode
	}
	// Used only for a release within maxReleaseDiffS of the file; one that
	// cannot be compared (no group_duration_ms, or a file of unknown
	// duration) is not used either.
	if m.GroupDurationMs == nil || q.DurationS <= 0 {
		return Result{Status: "not_found"}, nil
	}
	diff := math.Abs(*m.GroupDurationMs/1000 - q.DurationS)
	if diff > maxReleaseDiffS {
		return Result{Status: "not_found"}, nil
	}
	closeEnough := diff <= certainDiffS
	var out []segments.Segment
	for _, k := range []struct {
		kind    segments.Kind
		entries []entry
	}{
		{segments.KindIntro, m.Intro}, {segments.KindRecap, m.Recap},
		{segments.KindCredits, m.Credits}, {segments.KindPreview, m.Preview},
	} {
		for _, e := range k.entries {
			if s, ok := convert(k.kind, e, closeEnough); ok {
				out = append(out, s)
			}
		}
	}
	return Result{Segments: out, Status: "found"}, nil
}

func convert(kind segments.Kind, e entry, closeEnough bool) (segments.Segment, bool) {
	var start float64
	if e.StartMs != nil {
		start = *e.StartMs / 1000
	}
	s := segments.Segment{Kind: kind, StartS: start, Source: segments.SourceTheIntroDB}
	if e.EndMs == nil {
		if kind == segments.KindIntro || kind == segments.KindRecap {
			return s, false
		}
	} else {
		end := *e.EndMs / 1000
		if end <= 0 || end <= start {
			return s, false
		}
		s.EndS = &end
	}
	s.Certain = closeEnough && e.Confidence != nil && *e.Confidence >= certainConfidence &&
		e.SubmissionCount != nil && *e.SubmissionCount >= certainSubmissions
	return s, true
}
