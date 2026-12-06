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
)

const (
	DefaultBaseURL = "https://api.opensubtitles.com/api/v1"
	// The API allows about 5 requests per second per IP; stay at 2.
	defaultInterval = 500 * time.Millisecond
	defaultTimeout  = 30 * time.Second
	maxBody         = 16 << 20
)

var (
	// ErrQuota means no downloads are left (HTTP 406, or 429 on download).
	ErrQuota = errors.New("opensubtitles: download quota used up")
	// ErrUnauthorized means the key or login was rejected.
	ErrUnauthorized = errors.New("opensubtitles: unauthorized")
	// ErrUnavailable means a network failure or a 5xx; try again later.
	ErrUnavailable = errors.New("opensubtitles: service unavailable")
)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API base URL (tests).
func WithBaseURL(u string) Option { return func(c *Client) { c.base = strings.TrimRight(u, "/") } }

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.hc = h } }

// WithMinInterval sets the minimum time between two requests.
func WithMinInterval(d time.Duration) Option { return func(c *Client) { c.interval = d } }

// Client talks to OpenSubtitles. It is safe for concurrent use.
type Client struct {
	base, key, ua string
	hc            *http.Client
	interval      time.Duration

	mu      sync.Mutex // guards token, creds, last
	token   string
	user    string
	pass    string
	last    time.Time
	loginMu sync.Mutex
}

// New returns a client for the given API key and User-Agent ("Yomi v1.2").
func New(apiKey, userAgent string, opts ...Option) *Client {
	c := &Client{base: DefaultBaseURL, key: apiKey, ua: userAgent,
		hc: &http.Client{Timeout: defaultTimeout}, interval: defaultInterval}
	for _, o := range opts {
		o(c)
	}
	return c
}

// wait enforces the minimum interval between requests.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.last.Add(c.interval)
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

// do sends one request to the API (not to download links).
func (c *Client) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if err := c.wait(ctx); err != nil {
		return 0, nil, err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Api-Key", c.key)
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.mu.Lock()
	tok := c.token
	c.mu.Unlock()
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, fmt.Errorf("%w: %s %s", ErrUnavailable, method, path)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: reading %s", ErrUnavailable, path)
	}
	return resp.StatusCode, b, nil
}

// call runs do and, on 401 with stored credentials, logs in again once.
func (c *Client) call(ctx context.Context, method, path string, body any) (int, []byte, error) {
	status, b, err := c.do(ctx, method, path, body)
	if err != nil || status != http.StatusUnauthorized || path == "/login" {
		return status, b, err
	}
	c.mu.Lock()
	user, pass := c.user, c.pass
	c.mu.Unlock()
	if user == "" {
		return status, b, nil
	}
	if err := c.Login(ctx, user, pass); err != nil {
		return 0, nil, err
	}
	return c.do(ctx, method, path, body)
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
	status, b, err := c.do(ctx, http.MethodPost, "/login", map[string]string{"username": username, "password": password})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return statusErr(status, "/login")
	}
	var r struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &r) != nil || r.Token == "" {
		return errors.New("opensubtitles: login response without token")
	}
	c.mu.Lock()
	c.token, c.user, c.pass = r.Token, username, password
	c.mu.Unlock()
	return nil
}

// Query selects subtitles. Zero fields are not sent.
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
	v := url.Values{}
	if q.MovieHash != "" {
		v.Set("moviehash", strings.ToLower(q.MovieHash))
	}
	if q.TMDBID > 0 {
		v.Set("tmdb_id", strconv.FormatInt(q.TMDBID, 10))
	}
	if q.ParentTMDBID > 0 {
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
	if len(v) == 0 {
		return nil, errors.New("opensubtitles: empty query")
	}
	// url.Values.Encode sorts by key, which the API asks for.
	path := "/subtitles?" + v.Encode()
	status, b, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, statusErr(status, "/subtitles")
	}
	var r searchResp
	if err := json.Unmarshal(b, &r); err != nil {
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
		if a.HearingImpaired != b.HearingImpaired {
			return !a.HearingImpaired
		}
		if a.MachineTranslated != b.MachineTranslated {
			return !a.MachineTranslated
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
}

type downloadResp struct {
	Link         string `json:"link"`
	Remaining    int    `json:"remaining"`
	ResetTimeUTC string `json:"reset_time_utc"`
}

func (d downloadResp) quota() Quota {
	q := Quota{Remaining: d.Remaining}
	if t, err := time.Parse(time.RFC3339, d.ResetTimeUTC); err == nil {
		q.ResetAt = t
	}
	return q
}

// Download fetches a subtitle file. ErrQuota (with the quota) when none left.
func (c *Client) Download(ctx context.Context, fileID int64) ([]byte, Quota, error) {
	status, b, err := c.call(ctx, http.MethodPost, "/download", map[string]int64{"file_id": fileID})
	if err != nil {
		return nil, Quota{}, err
	}
	var d downloadResp
	_ = json.Unmarshal(b, &d)
	switch {
	case status == http.StatusNotAcceptable:
		return nil, d.quota(), ErrQuota
	case status == http.StatusTooManyRequests:
		return nil, d.quota(), ErrQuota
	case status != http.StatusOK:
		return nil, Quota{}, statusErr(status, "/download")
	}
	q := d.quota()
	if d.Link == "" {
		return nil, q, errors.New("opensubtitles: download response without link")
	}
	if err := c.wait(ctx); err != nil {
		return nil, q, err
	}
	// The link points at a file host: no API key or token is sent there.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.Link, nil)
	if err != nil {
		return nil, q, err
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, q, fmt.Errorf("%w: reading subtitle file", ErrUnavailable)
	}
	return data, q, nil
}

func decode(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
