// Package opensubtitles is a small client for the OpenSubtitles REST API
// v1 (https://api.opensubtitles.com/api/v1): login, search and download.
// It never logs the API key, password or token.
package opensubtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

const (
	DefaultBaseURL = "https://api.opensubtitles.com/api/v1"
	// The API allows about 5 requests per second per IP; stay at 2.
	defaultInterval = 500 * time.Millisecond
	loginInterval   = time.Second
	defaultTimeout  = 30 * time.Second
	maxAPIBody      = 4 << 20
	maxSubtitleSize = 5 << 20
	maxRetries429   = 3
	retryAfterCap   = 30 * time.Second
	retryAfterDef   = time.Second
)

var (
	// ErrQuota means no downloads are left (HTTP 406, or a body with remaining 0).
	ErrQuota = fmt.Errorf("opensubtitles: download quota used up: %w", subprovider.ErrQuota)
	// ErrUnauthorized means the key or login was rejected.
	ErrUnauthorized = fmt.Errorf("opensubtitles: unauthorized: %w", subprovider.ErrUnauthorized)
	// ErrUnavailable means a network failure, burst limit or 5xx; try again later.
	ErrUnavailable = fmt.Errorf("opensubtitles: service unavailable: %w", subprovider.ErrUnavailable)
	// ErrTooLarge means a response exceeded its size cap.
	ErrTooLarge = errors.New("opensubtitles: response too large")
)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API base URL (tests). It also disables the
// login base_url and allows plain-http download links.
func WithBaseURL(u string) Option {
	return func(c *Client) { c.base = strings.TrimRight(u, "/"); c.baseFixed = true }
}

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.hc = h } }

// WithMinInterval sets the minimum time between two requests.
func WithMinInterval(d time.Duration) Option { return func(c *Client) { c.interval = d } }

// Client talks to OpenSubtitles. It is safe for concurrent use.
type Client struct {
	key, ua   string
	hc        *http.Client
	interval  time.Duration
	loginGap  time.Duration
	retryDef  time.Duration
	baseFixed bool

	loginMu sync.Mutex // serialises logins; taken before mu
	mu      sync.Mutex // guards the fields below
	base    string
	token   string
	user    string
	pass    string
	last    time.Time
	lastLog time.Time
}

// New returns a client for the given API key and User-Agent ("Yomi v1.2").
func New(apiKey, userAgent string, opts ...Option) *Client {
	c := &Client{base: DefaultBaseURL, key: apiKey, ua: userAgent,
		hc: &http.Client{Timeout: defaultTimeout}, interval: defaultInterval,
		loginGap: loginInterval, retryDef: retryAfterDef}
	for _, o := range opts {
		o(c)
	}
	return c
}

// wait blocks until a request may be sent, at least gap after the previous
// one tracked in *slot. The slot is reserved only if ctx is still alive.
func (c *Client) wait(ctx context.Context, gap time.Duration, slot *time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	now := time.Now()
	at := slot.Add(gap)
	if at.Before(now) {
		at = now
	}
	*slot = at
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

// parseRetryAfter reads seconds or an HTTP date; capped, def when absent.
func parseRetryAfter(h string, def time.Duration, now time.Time) time.Duration {
	d := def
	if h = strings.TrimSpace(h); h != "" {
		if n, err := strconv.Atoi(h); err == nil && n >= 0 {
			d = time.Duration(n) * time.Second
		} else if t, err := http.ParseTime(h); err == nil {
			d = t.Sub(now)
		}
	}
	if d < 0 {
		d = 0
	}
	if d > retryAfterCap {
		d = retryAfterCap
	}
	return d
}

func readCapped(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooLarge
	}
	return b, nil
}

type reply struct {
	status int
	body   []byte
	token  string // bearer token the request used
}

// do sends one request to the API (not to download links). A 429 is a
// burst limit: it is retried after Retry-After, at most maxRetries429 times.
func (c *Client) do(ctx context.Context, method, path string, body any, auth bool) (reply, error) {
	for attempt := 0; ; attempt++ {
		gap, slot := c.interval, &c.last
		if path == "/login" {
			gap, slot = c.loginGap, &c.lastLog
		}
		if err := c.wait(ctx, gap, slot); err != nil {
			return reply{}, err
		}
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		c.mu.Lock()
		base, tok := c.base, ""
		if auth {
			tok = c.token
		}
		c.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
		if err != nil {
			return reply{}, err
		}
		req.Header.Set("Api-Key", c.key)
		req.Header.Set("User-Agent", c.ua)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := c.hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return reply{}, ctx.Err()
			}
			return reply{}, fmt.Errorf("%w: %s %s", ErrUnavailable, method, path)
		}
		b, err := readCapped(resp.Body, maxAPIBody)
		resp.Body.Close()
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				return reply{}, fmt.Errorf("%w: %s", ErrTooLarge, path)
			}
			return reply{}, fmt.Errorf("%w: reading %s", ErrUnavailable, path)
		}
		r := reply{status: resp.StatusCode, body: b, token: tok}
		if r.status == http.StatusTooManyRequests && attempt < maxRetries429 && !quotaBody(b) {
			d := parseRetryAfter(resp.Header.Get("Retry-After"), c.retryDef, time.Now())
			t := time.NewTimer(d)
			select {
			case <-ctx.Done():
				t.Stop()
				return reply{}, ctx.Err()
			case <-t.C:
			}
			continue
		}
		return r, nil
	}
}

// quotaBody reports whether a body explicitly says remaining is 0.
func quotaBody(b []byte) bool {
	var d struct {
		Remaining *int `json:"remaining"`
	}
	return json.Unmarshal(b, &d) == nil && d.Remaining != nil && *d.Remaining == 0
}

// call runs do and, on 401 with stored credentials, logs in again once
// (single-flight: if another request already refreshed the token, just retry).
func (c *Client) call(ctx context.Context, method, path string, body any) (reply, error) {
	r, err := c.do(ctx, method, path, body, true)
	if err != nil || r.status != http.StatusUnauthorized {
		return r, err
	}
	c.loginMu.Lock()
	c.mu.Lock()
	user, pass, cur := c.user, c.pass, c.token
	c.mu.Unlock()
	if user == "" {
		c.loginMu.Unlock()
		return r, nil
	}
	if cur == r.token {
		if err := c.login(ctx, user, pass); err != nil {
			c.loginMu.Unlock()
			return reply{}, err
		}
	}
	c.loginMu.Unlock()
	return c.do(ctx, method, path, body, true)
}

func statusErr(status int, path string) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ErrUnauthorized
	case status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("%w: %s status %d", ErrUnavailable, path, status)
	default:
		return fmt.Errorf("opensubtitles: %s status %d", path, status)
	}
}

// Login obtains a token and remembers the credentials for one re-login on 401.
func (c *Client) Login(ctx context.Context, username, password string) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	return c.login(ctx, username, password)
}

// login must run with loginMu held. It never sends a Bearer token.
func (c *Client) login(ctx context.Context, username, password string) error {
	r, err := c.do(ctx, http.MethodPost, "/login", map[string]string{"username": username, "password": password}, false)
	if err != nil {
		return err
	}
	if r.status != http.StatusOK {
		return statusErr(r.status, "/login")
	}
	var lr struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	if json.Unmarshal(r.body, &lr) != nil || lr.Token == "" {
		return errors.New("opensubtitles: login response without token")
	}
	c.mu.Lock()
	c.token, c.user, c.pass = lr.Token, username, password
	if u, ok := apiBase(lr.BaseURL); ok && !c.baseFixed {
		c.base = u
	}
	c.mu.Unlock()
	return nil
}

// apiBase turns the login base_url into https://<host>/api/v1 when the
// host is opensubtitles.com or a subdomain of it, without userinfo or port.
func apiBase(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	h := strings.ToLower(u.Hostname())
	if h != "opensubtitles.com" && !strings.HasSuffix(h, ".opensubtitles.com") {
		return "", false
	}
	return "https://" + h + "/api/v1", true
}

// Query selects subtitles. Zero fields are not sent. The worker searches
// by hash only first, then by TMDB ids only: when MovieHash is set the
// TMDB ids, season and episode are ignored. TMDBID (movie) and
// ParentTMDBID (series, with Season and Episode) are mutually exclusive.
type Query struct {
	MovieHash    string
	TMDBID       int64 // movie
	ParentTMDBID int64 // series, with Season and Episode
	Season       int
	Episode      int
	Languages    []string
}

// Candidate is one downloadable subtitle file.
type Candidate struct {
	FileID            int64
	Language          string
	HashMatch         bool
	HearingImpaired   bool
	MachineTranslated bool
	Trusted           bool
	Downloads         int
	Rating            float64
	Release           string
}

type searchResp struct {
	Data []struct {
		Attributes struct {
			Language          string  `json:"language"`
			HearingImpaired   bool    `json:"hearing_impaired"`
			MachineTranslated bool    `json:"machine_translated"`
			AITranslated      bool    `json:"ai_translated"`
			FromTrusted       bool    `json:"from_trusted"`
			MovieHashMatch    bool    `json:"moviehash_match"`
			DownloadCount     int     `json:"download_count"`
			Ratings           float64 `json:"ratings"`
			Release           string  `json:"release"`
			Files             []struct {
				FileID int64 `json:"file_id"`
			} `json:"files"`
		} `json:"attributes"`
	} `json:"data"`
}

// Search returns candidates, best first: hash match, not hearing-impaired,
// not machine translated, trusted uploader, downloads, rating.
func (c *Client) Search(ctx context.Context, q Query) ([]Candidate, error) {
	if q.TMDBID > 0 && q.ParentTMDBID > 0 {
		return nil, errors.New("opensubtitles: TMDBID and ParentTMDBID are mutually exclusive")
	}
	v := url.Values{}
	switch {
	case q.MovieHash != "":
		v.Set("moviehash", strings.ToLower(q.MovieHash))
	case q.TMDBID > 0:
		v.Set("tmdb_id", strconv.FormatInt(q.TMDBID, 10))
	case q.ParentTMDBID > 0:
		v.Set("parent_tmdb_id", strconv.FormatInt(q.ParentTMDBID, 10))
		if q.Season > 0 {
			v.Set("season_number", strconv.Itoa(q.Season))
		}
		if q.Episode > 0 {
			v.Set("episode_number", strconv.Itoa(q.Episode))
		}
	}
	if len(q.Languages) > 0 {
		l := make([]string, len(q.Languages))
		for i, s := range q.Languages {
			l[i] = strings.ToLower(s)
		}
		sort.Strings(l)
		v.Set("languages", strings.Join(l, ","))
	}
	if len(v) == 0 || (len(v) == 1 && v.Get("languages") != "") {
		return nil, errors.New("opensubtitles: empty query")
	}
	// url.Values.Encode sorts by key, which the API asks for.
	path := "/subtitles?" + v.Encode()
	rp, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if rp.status != http.StatusOK {
		return nil, statusErr(rp.status, "/subtitles")
	}
	var r searchResp
	if err := json.Unmarshal(rp.body, &r); err != nil {
		return nil, fmt.Errorf("opensubtitles: bad search response: %w", err)
	}
	var out []Candidate
	for _, d := range r.Data {
		a := d.Attributes
		if len(a.Files) == 0 {
			continue
		}
		out = append(out, Candidate{FileID: a.Files[0].FileID, Language: a.Language,
			HashMatch: a.MovieHashMatch, HearingImpaired: a.HearingImpaired,
			MachineTranslated: a.MachineTranslated || a.AITranslated, Trusted: a.FromTrusted,
			Downloads: a.DownloadCount, Rating: a.Ratings, Release: a.Release})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.HashMatch != b.HashMatch {
			return a.HashMatch
		}
		if a.MachineTranslated != b.MachineTranslated {
			return !a.MachineTranslated
		}
		if a.HearingImpaired != b.HearingImpaired {
			return !a.HearingImpaired
		}
		if a.Trusted != b.Trusted {
			return a.Trusted
		}
		if a.Downloads != b.Downloads {
			return a.Downloads > b.Downloads
		}
		return a.Rating > b.Rating
	})
	return out, nil
}

// Quota is the download allowance reported by the API.
type Quota struct {
	Remaining int
	ResetAt   time.Time
	// Counted: /download handed out a link, so the download counts against
	// the quota even when fetching the file then fails.
	Counted bool
}

type downloadResp struct {
	Link         string `json:"link"`
	Remaining    *int   `json:"remaining"`
	ResetTimeUTC string `json:"reset_time_utc"`
}

func (d downloadResp) quota() Quota {
	q := Quota{}
	if d.Remaining != nil {
		q.Remaining = *d.Remaining
	}
	if t, err := time.Parse(time.RFC3339, d.ResetTimeUTC); err == nil {
		q.ResetAt = t
	}
	return q
}

// Download fetches a subtitle file (raw bytes, at most 5 MiB; charset
// handling is the caller's). ErrQuota (with the quota) when none are left;
// a successful download with remaining 0 returns the data and Quota{0}.
// An error after /download answered comes with the quota (Counted).
func (c *Client) Download(ctx context.Context, fileID int64) ([]byte, Quota, error) {
	rp, err := c.call(ctx, http.MethodPost, "/download", map[string]int64{"file_id": fileID})
	if err != nil {
		return nil, Quota{}, err
	}
	var d downloadResp
	_ = json.Unmarshal(rp.body, &d)
	switch {
	case rp.status == http.StatusNotAcceptable,
		rp.status == http.StatusTooManyRequests && d.Remaining != nil && *d.Remaining == 0:
		return nil, d.quota(), ErrQuota
	case rp.status != http.StatusOK:
		return nil, Quota{}, statusErr(rp.status, "/download")
	}
	q := d.quota()
	q.Counted = true
	if d.Link == "" {
		return nil, q, errors.New("opensubtitles: download response without link")
	}
	lu, err := url.Parse(d.Link)
	if err != nil || (lu.Scheme != "https" && !(c.baseFixed && lu.Scheme == "http")) || lu.Host == "" {
		return nil, q, errors.New("opensubtitles: unusable download link")
	}
	if err := c.wait(ctx, c.interval, &c.last); err != nil {
		return nil, q, err
	}
	// The link points at a file host: no API key or token is sent there.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.Link, nil)
	if err != nil {
		return nil, q, errors.New("opensubtitles: unusable download link")
	}
	req.Header.Set("User-Agent", c.ua)
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, q, ctx.Err()
		}
		return nil, q, fmt.Errorf("%w: fetching subtitle file", ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, q, statusErr(resp.StatusCode, "download link")
	}
	if resp.ContentLength > maxSubtitleSize {
		return nil, q, fmt.Errorf("%w: subtitle file", ErrTooLarge)
	}
	data, err := readCapped(resp.Body, maxSubtitleSize)
	if err != nil {
		if errors.Is(err, ErrTooLarge) {
			return nil, q, fmt.Errorf("%w: subtitle file", ErrTooLarge)
		}
		return nil, q, fmt.Errorf("%w: reading subtitle file", ErrUnavailable)
	}
	return data, q, nil
}

// UserInfo reads the logged-in account's remaining downloads (GET
// /infos/user). Without Login it fails with ErrUnauthorized.
func (c *Client) UserInfo(ctx context.Context) (Quota, error) {
	rp, err := c.call(ctx, http.MethodGet, "/infos/user", nil)
	if err != nil {
		return Quota{}, err
	}
	if rp.status != http.StatusOK {
		return Quota{}, statusErr(rp.status, "/infos/user")
	}
	var r struct {
		Data struct {
			Remaining *int `json:"remaining_downloads"`
		} `json:"data"`
	}
	if json.Unmarshal(rp.body, &r) != nil || r.Data.Remaining == nil {
		return Quota{}, errors.New("opensubtitles: bad user info response")
	}
	return Quota{Remaining: *r.Data.Remaining}, nil
}
