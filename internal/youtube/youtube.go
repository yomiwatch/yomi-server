// Package youtube asks YouTube for the HLS master playlist of a video, so
// Yomi can play a trailer in its own players instead of a YouTube player.
//
// It uses YouTube's internal player API with a client that YouTube gives HLS
// to. YouTube changes these clients now and then: everything it depends on
// is in the constants below.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What YouTube needs to see. Change these when YouTube changes its clients.
const (
	defaultBase = "https://www.youtube.com"

	// The watch page, fetched for a visitor id, as a desktop browser.
	pageUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	pageLanguage  = "en-US,en;q=0.9"

	// The player API client: visionOS gets an HLS manifest.
	clientName      = "VISIONOS"
	clientNameID    = "101"
	clientVersion   = "1.02"
	clientMake      = "Apple"
	clientModel     = "RealityDevice17,1"
	clientOS        = "visionOS"
	clientOSVersion = "26.5.23O471"
	clientUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"
	clientOrigin    = "https://www.youtube.com"
	clientHL        = "en"
	clientGL        = "US"
)

const (
	maxPage   = 12 << 20 // watch page
	maxPlayer = 8 << 20  // player API answer

	visitorTTL = time.Hour
	okTTL      = 4 * time.Hour
	failTTL    = 30 * time.Minute
	expireLead = 10 * time.Minute // stop using a manifest this long before it expires
	maxCache   = 500
)

// Reasons in Error.
const (
	ReasonUnavailable   = "unavailable"    // removed, private or not playable
	ReasonSignIn        = "sign_in"        // YouTube wants a signed-in user (bot check)
	ReasonAgeRestricted = "age_restricted" // only for signed-in adults
	ReasonNoStream      = "no_stream"      // playable, but without HLS
	ReasonRefused       = "refused"        // YouTube answered with an HTTP error
	ReasonNetwork       = "network"        // YouTube could not be reached
	ReasonBadKey        = "bad_key"        // not a YouTube video id
)

// Error says why a video has no HLS stream.
type Error struct {
	Reason string // one of the Reason constants
	Detail string // YouTube's message or the underlying error
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return "youtube: " + e.Reason
	}
	return "youtube: " + e.Reason + ": " + e.Detail
}

var keyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

// ValidKey reports whether key looks like a YouTube video id.
func ValidKey(key string) bool { return keyRe.MatchString(key) }

// Reader finds HLS manifests. The zero value works; it is safe for
// concurrent use.
type Reader struct {
	Client *http.Client     // nil = http.DefaultClient
	Base   string           // "" = https://www.youtube.com
	Now    func() time.Time // nil = time.Now

	mu        sync.Mutex
	visitor   string
	visitorAt time.Time
	cache     map[string]cached
}

type cached struct {
	url   string
	err   *Error
	added time.Time
	until time.Time
}

// HLS returns the HLS master playlist URL of video key. Failures are an
// *Error.
func (r *Reader) HLS(ctx context.Context, key string) (string, error) {
	if !ValidKey(key) {
		return "", &Error{Reason: ReasonBadKey, Detail: fmt.Sprintf("%q", key)}
	}
	if u, err, ok := r.fromCache(key); ok {
		if err != nil {
			return "", err
		}
		return u, nil
	}

	u, err := r.fetch(ctx, key, true)
	if err != nil {
		var ye *Error
		if !errors.As(err, &ye) {
			ye = &Error{Reason: ReasonNetwork, Detail: err.Error()}
		}
		// A dropped connection or a cancel says nothing about the video, and
		// a bot check is worth trying again with a new visitor id.
		if ctx.Err() == nil && ye.Reason != ReasonNetwork && ye.Reason != ReasonSignIn {
			r.store(key, cached{err: ye}, failTTL)
		}
		return "", ye
	}
	if ttl := r.okTTL(u); ttl > 0 {
		r.store(key, cached{url: u}, ttl)
	}
	return u, nil
}

// fetch asks the player API; with retry, a bot check on a cached visitor id
// is tried once more with a fresh one.
func (r *Reader) fetch(ctx context.Context, key string, retry bool) (string, error) {
	visitor, fresh, err := r.visitorID(ctx, key)
	if err != nil {
		return "", err
	}
	u, err := r.player(ctx, key, visitor)
	var ye *Error
	if errors.As(err, &ye) && ye.Reason == ReasonSignIn {
		r.dropVisitor(visitor)
		if retry && !fresh {
			return r.fetch(ctx, key, false)
		}
	}
	return u, err
}

func (r *Reader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Reader) client() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return http.DefaultClient
}

func (r *Reader) base() string {
	if r.Base != "" {
		return strings.TrimRight(r.Base, "/")
	}
	return defaultBase
}

// --- visitor id

var visitorRe = regexp.MustCompile(`"VISITOR_DATA"\s*:\s*"((?:[^"\\]|\\.)*)"`)

// visitorID returns the cached visitor id, or reads a new one from the watch
// page of key; fresh says it was just read.
func (r *Reader) visitorID(ctx context.Context, key string) (id string, fresh bool, err error) {
	r.mu.Lock()
	if r.visitor != "" && r.now().Sub(r.visitorAt) < visitorTTL {
		id := r.visitor
		r.mu.Unlock()
		return id, false, nil
	}
	r.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base()+"/watch?v="+url.QueryEscape(key), nil)
	if err != nil {
		return "", false, &Error{Reason: ReasonNetwork, Detail: err.Error()}
	}
	req.Header.Set("User-Agent", pageUserAgent)
	req.Header.Set("Accept-Language", pageLanguage)
	body, err := r.do(req, maxPage)
	if err != nil {
		return "", false, err
	}
	id = extractVisitor(body)
	if id == "" {
		return "", false, &Error{Reason: ReasonRefused, Detail: "no visitor id in the watch page"}
	}
	r.mu.Lock()
	r.visitor, r.visitorAt = id, r.now()
	r.mu.Unlock()
	return id, true, nil
}

// extractVisitor finds "VISITOR_DATA":"..." in a watch page.
func extractVisitor(page []byte) string {
	m := visitorRe.FindSubmatch(page)
	if m == nil {
		return ""
	}
	var s string
	if err := json.Unmarshal(append(append([]byte{'"'}, m[1]...), '"'), &s); err != nil {
		return ""
	}
	return s
}

func (r *Reader) dropVisitor(id string) {
	r.mu.Lock()
	if r.visitor == id {
		r.visitor = ""
	}
	r.mu.Unlock()
}

// --- player API

type playerRequest struct {
	Context struct {
		Client playerClient `json:"client"`
	} `json:"context"`
	VideoID string `json:"videoId"`
}

type playerClient struct {
	ClientName    string `json:"clientName"`
	ClientVersion string `json:"clientVersion"`
	DeviceMake    string `json:"deviceMake"`
	DeviceModel   string `json:"deviceModel"`
	UserAgent     string `json:"userAgent"`
	OSName        string `json:"osName"`
	OSVersion     string `json:"osVersion"`
	HL            string `json:"hl"`
	GL            string `json:"gl"`
	VisitorData   string `json:"visitorData"`
}

type playerResponse struct {
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	StreamingData struct {
		HLSManifestURL string `json:"hlsManifestUrl"`
	} `json:"streamingData"`
}

func (r *Reader) player(ctx context.Context, key, visitor string) (string, error) {
	var pr playerRequest
	pr.VideoID = key
	pr.Context.Client = playerClient{
		ClientName: clientName, ClientVersion: clientVersion,
		DeviceMake: clientMake, DeviceModel: clientModel, UserAgent: clientUserAgent,
		OSName: clientOS, OSVersion: clientOSVersion,
		HL: clientHL, GL: clientGL, VisitorData: visitor,
	}
	b, err := json.Marshal(pr)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base()+"/youtubei/v1/player?prettyPrint=false", bytes.NewReader(b))
	if err != nil {
		return "", &Error{Reason: ReasonNetwork, Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", clientUserAgent)
	req.Header.Set("X-YouTube-Client-Name", clientNameID)
	req.Header.Set("X-YouTube-Client-Version", clientVersion)
	req.Header.Set("Origin", clientOrigin)
	req.Header.Set("X-Goog-Visitor-Id", visitor)
	body, err := r.do(req, maxPlayer)
	if err != nil {
		return "", err
	}
	var resp playerResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", &Error{Reason: ReasonRefused, Detail: "player answer: " + err.Error()}
	}
	return judge(resp)
}

// judge turns a player answer into a manifest URL or an *Error.
func judge(resp playerResponse) (string, error) {
	st, reason := resp.PlayabilityStatus.Status, resp.PlayabilityStatus.Reason
	if st == "OK" {
		if resp.StreamingData.HLSManifestURL == "" {
			return "", &Error{Reason: ReasonNoStream, Detail: "no HLS manifest"}
		}
		return resp.StreamingData.HLSManifestURL, nil
	}
	detail := st
	if reason != "" {
		detail = st + ": " + reason
	}
	switch {
	case strings.HasPrefix(st, "AGE_") || mentionsAge(reason):
		return "", &Error{Reason: ReasonAgeRestricted, Detail: detail}
	case st == "LOGIN_REQUIRED":
		return "", &Error{Reason: ReasonSignIn, Detail: detail}
	default: // ERROR, UNPLAYABLE, CONTENT_CHECK_REQUIRED, LIVE_STREAM_OFFLINE, ...
		return "", &Error{Reason: ReasonUnavailable, Detail: detail}
	}
}

var ageRe = regexp.MustCompile(`(?i)\bage\b`)

func mentionsAge(s string) bool { return ageRe.MatchString(s) }

// do sends req and reads at most limit bytes of a 200 answer.
func (r *Reader) do(req *http.Request, limit int64) ([]byte, error) {
	resp, err := r.client().Do(req)
	if err != nil {
		return nil, &Error{Reason: ReasonNetwork, Detail: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, &Error{Reason: ReasonRefused, Detail: fmt.Sprintf("%s %s: HTTP %d", req.Method, req.URL.Path, resp.StatusCode)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, &Error{Reason: ReasonNetwork, Detail: err.Error()}
	}
	return b, nil
}

// --- cache

// okTTL is how long manifest u stays usable: 4 hours, or until 10 minutes
// before its expire parameter.
func (r *Reader) okTTL(u string) time.Duration {
	ttl := okTTL
	if exp, ok := manifestExpiry(u); ok {
		if d := exp.Add(-expireLead).Sub(r.now()); d < ttl {
			ttl = d
		}
	}
	return ttl
}

// manifestExpiry reads the expire parameter (unix seconds) of a manifest URL,
// as a query parameter or as a /expire/N/ path pair.
func manifestExpiry(u string) (time.Time, bool) {
	p, err := url.Parse(u)
	if err != nil {
		return time.Time{}, false
	}
	v := p.Query().Get("expire")
	if v == "" {
		parts := strings.Split(p.Path, "/")
		for i := 0; i+1 < len(parts); i++ {
			if parts[i] == "expire" {
				v = parts[i+1]
				break
			}
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

func (r *Reader) fromCache(key string) (string, *Error, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cache[key]
	if !ok {
		return "", nil, false
	}
	if !r.now().Before(c.until) {
		delete(r.cache, key)
		return "", nil, false
	}
	return c.url, c.err, true
}

func (r *Reader) store(key string, c cached, ttl time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	c.added, c.until = now, now.Add(ttl)
	if r.cache == nil {
		r.cache = make(map[string]cached)
	}
	if _, ok := r.cache[key]; !ok && len(r.cache) >= maxCache {
		for k, e := range r.cache {
			if !now.Before(e.until) {
				delete(r.cache, k)
			}
		}
		for len(r.cache) >= maxCache {
			var oldest string
			var at time.Time
			for k, e := range r.cache {
				if oldest == "" || e.added.Before(at) {
					oldest, at = k, e.added
				}
			}
			delete(r.cache, oldest)
		}
	}
	r.cache[key] = c
}
