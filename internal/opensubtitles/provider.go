package opensubtitles

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

// API is the part of *Client the provider uses (tests pass a fake).
type API interface {
	Login(ctx context.Context, username, password string) error
	Search(ctx context.Context, q Query) ([]Candidate, error)
	Download(ctx context.Context, fileID int64) ([]byte, Quota, error)
	UserInfo(ctx context.Context) (Quota, error)
}

// Provider is OpenSubtitles.com as a subtitle provider.
type Provider struct {
	newAPI    func() API
	available bool

	mu       sync.Mutex // guards the fields below
	api      API
	user     string
	pass     string
	loggedIn bool
}

var _ subprovider.Provider = (*Provider)(nil)

// NewProvider returns the provider for an API key; it is available when
// the key is not empty.
func NewProvider(apiKey, userAgent string) *Provider {
	return ProviderFor(func() API { return New(apiKey, userAgent) }, apiKey != "")
}

// ProviderFor returns a provider that makes its API with newAPI (tests).
func ProviderFor(newAPI func() API, available bool) *Provider {
	return &Provider{newAPI: newAPI, available: available}
}

// Info describes the provider.
func (p *Provider) Info() subprovider.Info {
	return subprovider.Info{ID: "opensubtitles", Name: "OpenSubtitles.com", Quota: true,
		Fields: []subprovider.Field{
			{Name: "username", Setting: "opensubtitles_username", Max: 128, Optional: true},
			{Name: "password", Setting: "opensubtitles_password", Secret: true, Max: 256, Space: true, Optional: true},
		}}
}

// Available reports whether an API key is present.
func (p *Provider) Available() bool { return p.available }

// credentials returns the account of cfg; none (both empty) is allowed:
// OpenSubtitles then allows only a few downloads a day.
func credentials(cfg subprovider.Config) (user, pass string, err error) {
	user, pass = cfg["username"], cfg["password"]
	if (user == "") != (pass == "") {
		return "", "", fmt.Errorf("opensubtitles: user name and password go together: %w", subprovider.ErrNotConfigured)
	}
	return user, pass, nil
}

// session returns the API for the credentials, logged in when there is an
// account; the login is repeated only when the credentials change or the
// last one failed.
func (p *Provider) session(ctx context.Context, cfg subprovider.Config) (API, error) {
	user, pass, err := credentials(cfg)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.api == nil || p.user != user || p.pass != pass {
		p.api, p.user, p.pass, p.loggedIn = p.newAPI(), user, pass, false
	}
	if !p.loggedIn && user != "" {
		if err := p.api.Login(ctx, user, pass); err != nil {
			return nil, loginErr(err)
		}
		p.loggedIn = true
	}
	return p.api, nil
}

// loginErr maps a failed login: any failure that is not refused
// credentials, the quota, an outage or a cancel counts as an outage, so
// the worker skips the provider for the run instead of logging in again
// per file (the API key is shared).
func loginErr(err error) error {
	switch {
	case errors.Is(err, subprovider.ErrUnauthorized), errors.Is(err, subprovider.ErrUnavailable),
		errors.Is(err, subprovider.ErrQuota), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("%w: login: %v", ErrUnavailable, err)
}

// Search looks by file hash first; by TMDB ids only when the hash found
// nothing in the language.
func (p *Provider) Search(ctx context.Context, cfg subprovider.Config, q subprovider.Query) ([]subprovider.Candidate, error) {
	var steps []Query
	if q.Hash != "" {
		steps = append(steps, Query{MovieHash: q.Hash, Languages: []string{q.Language}})
	}
	switch {
	case q.Kind == "movie" && q.TMDBID > 0:
		steps = append(steps, Query{TMDBID: q.TMDBID, Languages: []string{q.Language}})
	case q.Kind == "episode" && q.ParentTMDBID > 0 && q.Season > 0 && q.Episode > 0:
		steps = append(steps, Query{ParentTMDBID: q.ParentTMDBID, Season: q.Season, Episode: q.Episode, Languages: []string{q.Language}})
	}
	if len(steps) == 0 {
		return nil, nil
	}
	api, err := p.session(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var out []subprovider.Candidate
	seen := map[int64]bool{}
	for _, s := range steps {
		if len(out) > 0 {
			break
		}
		found, err := api.Search(ctx, s)
		if err != nil {
			return nil, err
		}
		for _, c := range found {
			if seen[c.FileID] || candLang(c.Language) != q.Language {
				continue
			}
			seen[c.FileID] = true
			// Found by the hash search: a hash match, whatever the API says.
			out = append(out, subprovider.Candidate{Ref: strconv.FormatInt(c.FileID, 10), Language: c.Language,
				HashMatch: c.HashMatch || s.MovieHash != ""})
		}
	}
	return out, nil
}

// Download fetches the subtitle of a candidate.
func (p *Provider) Download(ctx context.Context, cfg subprovider.Config, c subprovider.Candidate) ([]byte, subprovider.Quota, error) {
	id, err := strconv.ParseInt(c.Ref, 10, 64)
	if err != nil {
		return nil, subprovider.Quota{}, fmt.Errorf("opensubtitles: bad subtitle ref %q", c.Ref)
	}
	api, err := p.session(ctx, cfg)
	if err != nil {
		return nil, subprovider.Quota{}, err
	}
	data, q, err := api.Download(ctx, id)
	return data, subprovider.Quota{Remaining: q.Remaining, ResetAt: q.ResetAt, Counted: q.Counted}, err
}

// Test logs in afresh and reads the remaining downloads. A good login
// becomes the session of the searches; a failed one leaves it alone.
// Without an account there is nothing to test: the remaining downloads
// are unknown.
func (p *Provider) Test(ctx context.Context, cfg subprovider.Config) (*int, error) {
	user, pass, err := credentials(cfg)
	if err != nil || user == "" {
		return nil, err
	}
	api := p.newAPI()
	if err := api.Login(ctx, user, pass); err != nil {
		return nil, err
	}
	q, err := api.UserInfo(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.api, p.user, p.pass, p.loggedIn = api, user, pass, true
	p.mu.Unlock()
	n := q.Remaining
	return &n, nil
}

// candLang is the ISO 639-1 code of an OpenSubtitles language ("pt-BR").
func candLang(l string) string {
	base, _, _ := strings.Cut(l, "-")
	return subs.ISO1(base)
}
