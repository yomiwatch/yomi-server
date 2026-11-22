// Package tmdb praat met The Movie Database (API v3) en verrijkt items in
// de database met Nederlandse titels, overzichten en afbeeldingen.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultBaseURL      = "https://api.themoviedb.org/3"
	DefaultImageBaseURL = "https://image.tmdb.org/t/p"

	langNL = "nl-NL"
	langEN = "en-US"

	// minInterval houdt het aantal verzoeken op maximaal 20 per seconde.
	minInterval = time.Second / 20
	maxRetries  = 3
	// defaultRetryAfter geldt als een 429 geen bruikbare Retry-After heeft.
	defaultRetryAfter = 2 * time.Second
)

// ErrNoKey betekent dat er geen TMDB-sleutel is ingesteld.
var ErrNoKey = errors.New("geen TMDB-sleutel ingesteld")

// APIError is een niet-2xx-antwoord van TMDB.
type APIError struct {
	Path   string
	Status int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TMDB %s: status %d", e.Path, e.Status)
}

// IsNotFound meldt of err een 404 van TMDB is.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// Client is een TMDB-client met snelheidsbegrenzing.
type Client struct {
	key          func() string
	baseURL      string
	imageBaseURL string
	http         *http.Client
	sleep        func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time // vroegste moment voor het volgende verzoek
}

// New maakt een client. key wordt bij elk verzoek opnieuw opgevraagd, zodat
// de sleutel tijdens het draaien kan veranderen. Lege URL's geven de
// standaardadressen van TMDB.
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

// HasKey meldt of er een sleutel beschikbaar is.
func (c *Client) HasKey() bool { return strings.TrimSpace(c.key()) != "" }

// ImageURL geeft de volledige afbeeldings-URL voor size (bijv. "w780") en
// het TMDB-pad, of "" als het pad leeg is.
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

// wait reserveert een plek voor een verzoek en wacht daarop.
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

// get doet een GET op path met params en decodeert het antwoord in out.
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
			// Geen %w: de oorspronkelijke fout bevat de URL met sleutel.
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
			return fmt.Errorf("TMDB %s: antwoord onleesbaar: %s", path, scrub(err, key))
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

// scrub haalt de sleutel uit een foutmelding.
func scrub(err error, key string) string {
	s := err.Error()
	if key != "" {
		s = strings.ReplaceAll(s, url.QueryEscape(key), "***")
		s = strings.ReplaceAll(s, key, "***")
	}
	return s
}

// Result is één zoekresultaat (film of serie).
type Result struct {
	ID            int64
	Title         string
	OriginalTitle string
	Year          int
	Popularity    float64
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
		})
	}
	return out
}

// SearchMovie zoekt films op titel (en jaar, als dat niet 0 is).
func (c *Client) SearchMovie(ctx context.Context, title string, year int) ([]Result, error) {
	p := url.Values{"query": {title}, "language": {langNL}}
	if year > 0 {
		p.Set("year", strconv.Itoa(year))
	}
	var r searchResponse
	if err := c.get(ctx, "/search/movie", p, &r); err != nil {
		return nil, err
	}
	return r.results(), nil
}

// SearchTV zoekt series op titel (en jaar van eerste uitzending).
func (c *Client) SearchTV(ctx context.Context, title string, year int) ([]Result, error) {
	p := url.Values{"query": {title}, "language": {langNL}}
	if year > 0 {
		p.Set("first_air_date_year", strconv.Itoa(year))
	}
	var r searchResponse
	if err := c.get(ctx, "/search/tv", p, &r); err != nil {
		return nil, err
	}
	return r.results(), nil
}

// Details zijn de gegevens van een film of serie.
type Details struct {
	ID           int64
	Title        string
	Overview     string
	Year         int
	PosterPath   string
	BackdropPath string
}

type detailsResponse struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	Name         string `json:"name"`
	Overview     string `json:"overview"`
	ReleaseDate  string `json:"release_date"`
	FirstAirDate string `json:"first_air_date"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

func (c *Client) details(ctx context.Context, path string) (Details, error) {
	var r detailsResponse
	if err := c.get(ctx, path, url.Values{"language": {langNL}}, &r); err != nil {
		return Details{}, err
	}
	d := Details{
		ID: r.ID, Title: first(r.Title, r.Name), Overview: r.Overview,
		Year:       yearOf(first(r.ReleaseDate, r.FirstAirDate)),
		PosterPath: r.PosterPath, BackdropPath: r.BackdropPath,
	}
	if strings.TrimSpace(d.Overview) == "" {
		var en detailsResponse
		if err := c.get(ctx, path, url.Values{"language": {langEN}}, &en); err != nil {
			return Details{}, err
		}
		d.Overview = en.Overview
	}
	return d, nil
}

// Movie haalt filmdetails op (nl-NL, overzicht terugvallend op en-US).
func (c *Client) Movie(ctx context.Context, id int64) (Details, error) {
	return c.details(ctx, fmt.Sprintf("/movie/%d", id))
}

// TV haalt seriedetails op (nl-NL, overzicht terugvallend op en-US).
func (c *Client) TV(ctx context.Context, id int64) (Details, error) {
	return c.details(ctx, fmt.Sprintf("/tv/%d", id))
}

// Episode is één aflevering in een seizoen.
type Episode struct {
	ID        int64  `json:"id"`
	Number    int    `json:"episode_number"`
	Name      string `json:"name"`
	Overview  string `json:"overview"`
	StillPath string `json:"still_path"`
}

// SeasonDetails zijn de gegevens van een seizoen met zijn afleveringen.
type SeasonDetails struct {
	ID         int64     `json:"id"`
	Number     int       `json:"season_number"`
	Name       string    `json:"name"`
	Overview   string    `json:"overview"`
	AirDate    string    `json:"air_date"`
	PosterPath string    `json:"poster_path"`
	Episodes   []Episode `json:"episodes"`
}

// Season haalt seizoen n van serie tvID op; lege overzichten (van het
// seizoen of afleveringen) worden aangevuld uit en-US.
func (c *Client) Season(ctx context.Context, tvID int64, n int) (SeasonDetails, error) {
	path := fmt.Sprintf("/tv/%d/season/%d", tvID, n)
	var s SeasonDetails
	if err := c.get(ctx, path, url.Values{"language": {langNL}}, &s); err != nil {
		return SeasonDetails{}, err
	}
	missing := strings.TrimSpace(s.Overview) == ""
	for _, e := range s.Episodes {
		if strings.TrimSpace(e.Overview) == "" {
			missing = true
		}
	}
	if !missing {
		return s, nil
	}
	var en SeasonDetails
	if err := c.get(ctx, path, url.Values{"language": {langEN}}, &en); err != nil {
		return SeasonDetails{}, err
	}
	if strings.TrimSpace(s.Overview) == "" {
		s.Overview = en.Overview
	}
	byNum := map[int]string{}
	for _, e := range en.Episodes {
		byNum[e.Number] = e.Overview
	}
	for i := range s.Episodes {
		if strings.TrimSpace(s.Episodes[i].Overview) == "" {
			s.Episodes[i].Overview = byNum[s.Episodes[i].Number]
		}
	}
	return s, nil
}

// Image is één afbeelding uit /images.
type Image struct {
	FilePath    string  `json:"file_path"`
	Lang        *string `json:"iso_639_1"`
	VoteAverage float64 `json:"vote_average"`
}

// Images zijn de afbeeldingen van een film of serie.
type Images struct {
	Logos     []Image `json:"logos"`
	Posters   []Image `json:"posters"`
	Backdrops []Image `json:"backdrops"`
}

// Logo geeft het beste logo: Nederlands, dan Engels, dan zonder taal;
// binnen een taal het hoogst gewaardeerde. "" als er geen geschikt is.
func (im Images) Logo() string {
	for _, lang := range []string{"nl", "en", ""} {
		best, bestVote := "", -1.0
		for _, l := range im.Logos {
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

// Images haalt de afbeeldingen op; kind is "movie" of "tv".
func (c *Client) Images(ctx context.Context, kind string, id int64) (Images, error) {
	if kind != "movie" && kind != "tv" {
		return Images{}, fmt.Errorf("onbekend soort %q", kind)
	}
	var im Images
	err := c.get(ctx, fmt.Sprintf("/%s/%d/images", kind, id), url.Values{"include_image_language": {"nl,en,null"}}, &im)
	return im, err
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// yearOf haalt het jaar uit een datum als "2010-07-15"; 0 als onbekend.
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
