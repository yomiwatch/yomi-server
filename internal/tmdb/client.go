// Package tmdb talks to The Movie Database (API v3) and enriches items in
// the database with titles, overviews and images. Metadata is fetched in
// the metadata language (see Client.SetLanguage; English, en-US, by
// default), with English (en-US) as fallback for missing titles and
// overviews.
package tmdb

import (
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

	"github.com/yomiwatch/yomi-server/internal/subs"
)

const (
	DefaultBaseURL      = "https://api.themoviedb.org/3"
	DefaultImageBaseURL = "https://image.tmdb.org/t/p"

	// DefaultLanguage is the metadata language of servers that have not
	// stored one. Setup stores one; servers set up before the setting
	// got nl-NL stored by a database migration (version 14).
	DefaultLanguage = "en-US"
	// FallbackLanguage fills in titles and overviews that are missing in
	// the metadata language.
	FallbackLanguage = "en-US"

	// minInterval keeps the number of requests at no more than 20 per second.
	minInterval = time.Second / 20
	maxRetries  = 3
	// defaultRetryAfter applies if a 429 has no usable Retry-After.
	defaultRetryAfter = 2 * time.Second
)

// ErrNoKey means no TMDB key is configured.
var ErrNoKey = errors.New("no TMDB key configured")

// APIError is a non-2xx response from TMDB.
type APIError struct {
	Path   string
	Status int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TMDB %s: status %d", e.Path, e.Status)
}

// IsNotFound reports whether err is a 404 from TMDB.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// Client is a rate-limited TMDB client.
type Client struct {
	key          func() string
	baseURL      string
	imageBaseURL string
	http         *http.Client
	sleep        func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time // earliest moment for the next request

	langMu sync.Mutex
	lang   func() string // the metadata language; see SetLanguage
}

var languageRe = regexp.MustCompile(`^[a-z]{2}-[A-Z]{2}$`)

// ValidLanguage reports whether s is a language in TMDB's format: an ISO
// 639-1 language and an ISO 3166-1 country, like "nl-NL" or "pt-BR".
func ValidLanguage(s string) bool { return languageRe.MatchString(s) }

// SetLanguage sets where the client reads the metadata language from; it
// is read again for every lookup. Without it, or when f returns an
// invalid language, DefaultLanguage applies.
func (c *Client) SetLanguage(f func() string) {
	c.langMu.Lock()
	c.lang = f
	c.langMu.Unlock()
}

// Language returns the metadata language in effect.
func (c *Client) Language() string {
	c.langMu.Lock()
	f := c.lang
	c.langMu.Unlock()
	if f != nil {
		if l := f(); ValidLanguage(l) {
			return l
		}
	}
	return DefaultLanguage
}

// imageLanguage is the ISO 639-1 part of a metadata language ("nl-NL": "nl").
func imageLanguage(lang string) string {
	l, _, _ := strings.Cut(lang, "-")
	return l
}

// New creates a client. key is called again for every request, so the key
// can change while running. Empty URLs give TMDB's default addresses.
func New(key func() string, baseURL, imageBaseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if imageBaseURL == "" {
		imageBaseURL = DefaultImageBaseURL
	}
	return &Client{
		key:          key,
		baseURL:      strings.TrimRight(baseURL, "/"),
		imageBaseURL: strings.TrimRight(imageBaseURL, "/"),
		http:         &http.Client{Timeout: 15 * time.Second},
		sleep:        sleepCtx,
	}
}

// HasKey reports whether a key is available.
func (c *Client) HasKey() bool { return strings.TrimSpace(c.key()) != "" }

// ImageURL returns the full image URL for size (e.g. "w780") and the TMDB
// path, or "" if the path is empty.
func (c *Client) ImageURL(size, path string) string {
	if path == "" {
		return ""
	}
	return c.imageBaseURL + "/" + size + "/" + strings.TrimLeft(path, "/")
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// wait reserves a slot for a request and waits for it.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(minInterval)
	c.mu.Unlock()
	return sleepCtx(ctx, time.Until(at))
}

// get does a GET on path with params and decodes the response into out.
func (c *Client) get(ctx context.Context, path string, params url.Values, out any) error {
	key := strings.TrimSpace(c.key())
	if key == "" {
		return ErrNoKey
	}
	q := url.Values{}
	for k, v := range params {
		q[k] = v
	}
	q.Set("api_key", key)
	full := c.baseURL + path + "?" + q.Encode()

	for attempt := 0; ; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
		if err != nil {
			return fmt.Errorf("TMDB %s: %s", path, scrub(err, key))
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// No %w: the original error contains the URL with the key.
			return fmt.Errorf("TMDB %s: %s", path, scrub(err, key))
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries {
			d := retryAfter(resp.Header.Get("Retry-After"))
			io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
			resp.Body.Close()
			if err := c.sleep(ctx, d); err != nil {
				return err
			}
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return &APIError{Path: path, Status: resp.StatusCode}
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return fmt.Errorf("TMDB %s: unreadable response: %s", path, scrub(err, key))
		}
		return nil
	}
}

func retryAfter(h string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && n >= 0 && n <= 60 {
		return time.Duration(n) * time.Second
	}
	return defaultRetryAfter
}

// scrub removes the key from an error message.
func scrub(err error, key string) string {
	s := err.Error()
	if key != "" {
		s = strings.ReplaceAll(s, url.QueryEscape(key), "***")
		s = strings.ReplaceAll(s, key, "***")
	}
	return s
}

// Result is one search result (movie or series).
type Result struct {
	ID            int64
	Title         string
	OriginalTitle string
	Year          int
	Popularity    float64
	Overview      string
	PosterPath    string
}

type searchResponse struct {
	Results []struct {
		ID            int64   `json:"id"`
		Title         string  `json:"title"`
		OriginalTitle string  `json:"original_title"`
		ReleaseDate   string  `json:"release_date"`
		Name          string  `json:"name"`
		OriginalName  string  `json:"original_name"`
		FirstAirDate  string  `json:"first_air_date"`
		Popularity    float64 `json:"popularity"`
		Overview      string  `json:"overview"`
		PosterPath    string  `json:"poster_path"`
	} `json:"results"`
}

func (s searchResponse) results() []Result {
	out := make([]Result, 0, len(s.Results))
	for _, r := range s.Results {
		out = append(out, Result{
			ID:            r.ID,
			Title:         first(r.Title, r.Name),
			OriginalTitle: first(r.OriginalTitle, r.OriginalName),
			Year:          yearOf(first(r.ReleaseDate, r.FirstAirDate)),
			Popularity:    r.Popularity,
			Overview:      r.Overview,
			PosterPath:    r.PosterPath,
		})
	}
	return out
}

// SearchMovie searches movies by title (and year, if not 0).
func (c *Client) SearchMovie(ctx context.Context, title string, year int) ([]Result, error) {
	p := url.Values{"query": {title}, "language": {c.Language()}}
	if year > 0 {
		p.Set("year", strconv.Itoa(year))
	}
	var r searchResponse
	if err := c.get(ctx, "/search/movie", p, &r); err != nil {
		return nil, err
	}
	return r.results(), nil
}

// SearchTV searches series by title (and year of first air date).
func (c *Client) SearchTV(ctx context.Context, title string, year int) ([]Result, error) {
	p := url.Values{"query": {title}, "language": {c.Language()}}
	if year > 0 {
		p.Set("first_air_date_year", strconv.Itoa(year))
	}
	var r searchResponse
	if err := c.get(ctx, "/search/tv", p, &r); err != nil {
		return nil, err
	}
	return r.results(), nil
}

// Details are the data of a movie or series.
type Details struct {
	ID           int64
	Title        string
	Overview     string
	Year         int
	PosterPath   string
	BackdropPath string
	// OriginalLanguage is the language the movie or series was made in,
	// ISO 639-1 ("" = unknown).
	OriginalLanguage string
	// Genres are the genres in TMDB's order, named in the metadata language.
	Genres []Genre
	// Collection is the collection a movie belongs to (nil: none).
	Collection *CollectionRef
}

// Genre is a TMDB genre: its id (the same in every language) and name.
type Genre struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// CollectionRef is a movie's belongs_to_collection: the collection's id,
// name and images in the metadata language.
type CollectionRef struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

type detailsResponse struct {
	ID                  int64          `json:"id"`
	Title               string         `json:"title"`
	Name                string         `json:"name"`
	Overview            string         `json:"overview"`
	ReleaseDate         string         `json:"release_date"`
	FirstAirDate        string         `json:"first_air_date"`
	PosterPath          string         `json:"poster_path"`
	BackdropPath        string         `json:"backdrop_path"`
	OriginalLanguage    string         `json:"original_language"`
	Genres              []Genre        `json:"genres"`
	BelongsToCollection *CollectionRef `json:"belongs_to_collection"`
}

func (c *Client) details(ctx context.Context, path string) (Details, error) {
	lang := c.Language()
	var r detailsResponse
	if err := c.get(ctx, path, url.Values{"language": {lang}}, &r); err != nil {
		return Details{}, err
	}
	d := Details{
		ID: r.ID, Title: first(r.Title, r.Name), Overview: r.Overview,
		Year:       yearOf(first(r.ReleaseDate, r.FirstAirDate)),
		PosterPath: r.PosterPath, BackdropPath: r.BackdropPath,
		OriginalLanguage: originalLanguage(r.OriginalLanguage), Genres: r.Genres,
	}
	if r.BelongsToCollection != nil && r.BelongsToCollection.ID != 0 {
		d.Collection = r.BelongsToCollection
	}
	if lang != FallbackLanguage && (blank(d.Title) || blank(d.Overview)) {
		var en detailsResponse
		if err := c.get(ctx, path, url.Values{"language": {FallbackLanguage}}, &en); err != nil {
			return Details{}, err
		}
		if blank(d.Title) {
			d.Title = first(en.Title, en.Name)
		}
		if blank(d.Overview) {
			d.Overview = en.Overview
		}
	}
	return d, nil
}

// originalLanguage is TMDB's original_language as ISO 639-1; "" for one
// it does not know or "xx" (no language). TMDB's own "cn" (Cantonese) is
// Chinese, as files tag it (chi, zho).
func originalLanguage(code string) string {
	if strings.EqualFold(code, "cn") {
		return "zh"
	}
	return subs.ISO1(code)
}

// Movie fetches movie details in the metadata language; a missing title
// or overview comes from en-US.
func (c *Client) Movie(ctx context.Context, id int64) (Details, error) {
	return c.details(ctx, fmt.Sprintf("/movie/%d", id))
}

// MovieCollection fetches only the collection a movie belongs to (nil:
// none), in one request in the metadata language.
func (c *Client) MovieCollection(ctx context.Context, id int64) (*CollectionRef, error) {
	var r detailsResponse
	if err := c.get(ctx, fmt.Sprintf("/movie/%d", id), url.Values{"language": {c.Language()}}, &r); err != nil {
		return nil, err
	}
	if r.BelongsToCollection == nil || r.BelongsToCollection.ID == 0 {
		return nil, nil
	}
	return r.BelongsToCollection, nil
}

// CollectionDetails are the data of a collection.
type CollectionDetails struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Overview     string `json:"overview"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

// Collection fetches a collection in the metadata language; a missing name
// or overview comes from en-US.
func (c *Client) Collection(ctx context.Context, id int64) (CollectionDetails, error) {
	path := fmt.Sprintf("/collection/%d", id)
	lang := c.Language()
	var d CollectionDetails
	if err := c.get(ctx, path, url.Values{"language": {lang}}, &d); err != nil {
		return CollectionDetails{}, err
	}
	if lang != FallbackLanguage && (blank(d.Name) || blank(d.Overview)) {
		var en CollectionDetails
		if err := c.get(ctx, path, url.Values{"language": {FallbackLanguage}}, &en); err != nil {
			return CollectionDetails{}, err
		}
		if blank(d.Name) {
			d.Name = en.Name
		}
		if blank(d.Overview) {
			d.Overview = en.Overview
		}
	}
	return d, nil
}

// TV fetches series details in the metadata language; a missing title or
// overview comes from en-US.
func (c *Client) TV(ctx context.Context, id int64) (Details, error) {
	return c.details(ctx, fmt.Sprintf("/tv/%d", id))
}

// Episode is one episode in a season.
type Episode struct {
	ID        int64  `json:"id"`
	Number    int    `json:"episode_number"`
	Name      string `json:"name"`
	Overview  string `json:"overview"`
	StillPath string `json:"still_path"`
}

// SeasonDetails are the data of a season with its episodes.
type SeasonDetails struct {
	ID         int64     `json:"id"`
	Number     int       `json:"season_number"`
	Name       string    `json:"name"`
	Overview   string    `json:"overview"`
	AirDate    string    `json:"air_date"`
	PosterPath string    `json:"poster_path"`
	Episodes   []Episode `json:"episodes"`
}

// Season fetches season n of series tvID in the metadata language; empty
// names and overviews (of the season or its episodes) are filled in from
// en-US.
func (c *Client) Season(ctx context.Context, tvID int64, n int) (SeasonDetails, error) {
	path := fmt.Sprintf("/tv/%d/season/%d", tvID, n)
	lang := c.Language()
	var s SeasonDetails
	if err := c.get(ctx, path, url.Values{"language": {lang}}, &s); err != nil {
		return SeasonDetails{}, err
	}
	missing := blank(s.Name) || blank(s.Overview)
	for _, e := range s.Episodes {
		if blank(e.Name) || blank(e.Overview) {
			missing = true
		}
	}
	if !missing || lang == FallbackLanguage {
		return s, nil
	}
	var en SeasonDetails
	if err := c.get(ctx, path, url.Values{"language": {FallbackLanguage}}, &en); err != nil {
		return SeasonDetails{}, err
	}
	if blank(s.Name) {
		s.Name = en.Name
	}
	if blank(s.Overview) {
		s.Overview = en.Overview
	}
	byNum := map[int]Episode{}
	for _, e := range en.Episodes {
		byNum[e.Number] = e
	}
	for i := range s.Episodes {
		e := &s.Episodes[i]
		if blank(e.Name) {
			e.Name = byNum[e.Number].Name
		}
		if blank(e.Overview) {
			e.Overview = byNum[e.Number].Overview
		}
	}
	return s, nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// Image is one image from /images.
type Image struct {
	FilePath    string  `json:"file_path"`
	Lang        *string `json:"iso_639_1"`
	VoteAverage float64 `json:"vote_average"`
}

// Images are the images of a movie, series or collection.
type Images struct {
	Logos     []Image `json:"logos"`
	Posters   []Image `json:"posters"`
	Backdrops []Image `json:"backdrops"`
}

// Logo returns the best logo for metadata language lang (e.g. "nl-NL"):
// in its language, then English, then language-neutral; within a language
// the highest rated. "" if none is suitable.
func (im Images) Logo(lang string) string { return bestImage(im.Logos, imageLanguages(lang)) }

// Poster returns the best poster for metadata language lang, in the order
// of Logo. "" if none is suitable: then the caller keeps TMDB's own pick
// (poster_path), which falls back to the most voted poster in any
// language, for example a German one for a collection without a Dutch or
// English poster.
func (im Images) Poster(lang string) string { return bestImage(im.Posters, imageLanguages(lang)) }

// Backdrop returns the best backdrop for metadata language lang: without
// text (language-neutral) first, then in its language, then English. ""
// if none is suitable.
func (im Images) Backdrop(lang string) string {
	l := imageLanguages(lang)
	return bestImage(im.Backdrops, append([]string{""}, l[:len(l)-1]...))
}

// bestImage returns the highest rated image of the first language in langs
// ("" = no language) that has one.
func bestImage(list []Image, langs []string) string {
	for _, lang := range langs {
		best, bestVote := "", -1.0
		for _, l := range list {
			ll := ""
			if l.Lang != nil {
				ll = *l.Lang
			}
			if ll == lang && l.FilePath != "" && l.VoteAverage > bestVote {
				best, bestVote = l.FilePath, l.VoteAverage
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// imageLanguages are the image languages for metadata language lang, in
// order of preference: its language, English, none ("").
func imageLanguages(lang string) []string {
	l := imageLanguage(lang)
	if l == "" || l == "en" {
		return []string{"en", ""}
	}
	return []string{l, "en", ""}
}

// Images fetches the images in the metadata language, English and without
// language; kind is "movie", "tv" or "collection" (no logos).
func (c *Client) Images(ctx context.Context, kind string, id int64) (Images, error) {
	if kind != "movie" && kind != "tv" && kind != "collection" {
		return Images{}, fmt.Errorf("unknown kind %q", kind)
	}
	langs := imageLanguages(c.Language())
	langs[len(langs)-1] = "null"
	var im Images
	err := c.get(ctx, fmt.Sprintf("/%s/%d/images", kind, id), url.Values{"include_image_language": {strings.Join(langs, ",")}}, &im)
	return im, err
}

// first returns the first of s that is not "".
func first(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// yearOf extracts the year from a date like "2010-07-15"; 0 if unknown.
func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return y
}
