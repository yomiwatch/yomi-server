package tmdb

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// RatingLevel is one label of a rating system with the age it stands for.
type RatingLevel struct {
	Label string `json:"label"`
	Age   int    `json:"age"`
}

// RatingSystem is the age rating system of a country: its levels (one
// label per age, ascending, from 0 to 18) and the certifications TMDB
// uses for it.
type RatingSystem struct {
	Country string        `json:"country"` // ISO 3166-1 alpha-2
	Name    string        `json:"name"`
	Levels  []RatingLevel `json:"levels"`
	certs   map[string]int
}

// DefaultRatingCountry is the rating country of servers that have not
// chosen one (also after an upgrade).
const DefaultRatingCountry = "NL"

// fallbackRatingCountry is used when TMDB has no certification for the
// selected country; its ages are converted to the selected system.
const fallbackRatingCountry = "US"

var kijkwijzerLevels = []RatingLevel{{"AL", 0}, {"6", 6}, {"9", 9}, {"12", 12}, {"14", 14}, {"16", 16}, {"18", 18}}

// ratingSystems are the supported countries, in the order the admin UI
// offers them.
var ratingSystems = []RatingSystem{
	{Country: "NL", Name: "Kijkwijzer", Levels: kijkwijzerLevels,
		certs: map[string]int{"AL": 0, "6": 6, "9": 9, "12": 12, "14": 14, "16": 16, "18": 18}},
	{Country: "US", Name: "MPA / TV Parental Guidelines",
		Levels: []RatingLevel{{"G / TV-Y / TV-G", 0}, {"TV-Y7", 7}, {"PG / TV-PG", 10}, {"PG-13", 13},
			{"TV-14", 14}, {"R / TV-MA", 17}, {"NC-17", 18}},
		certs: map[string]int{"G": 0, "PG": 10, "PG-13": 13, "R": 17, "NC-17": 18,
			"TV-Y": 0, "TV-Y7": 7, "TV-Y7-FV": 7, "TV-G": 0, "TV-PG": 10, "TV-14": 14, "TV-MA": 17}},
	{Country: "GB", Name: "BBFC",
		Levels: []RatingLevel{{"U", 0}, {"PG", 8}, {"12A / 12", 12}, {"15", 15}, {"18", 18}},
		certs:  map[string]int{"U": 0, "UC": 0, "PG": 8, "12A": 12, "12": 12, "15": 15, "18": 18, "R18": 18}},
	{Country: "DE", Name: "FSK",
		Levels: []RatingLevel{{"FSK 0", 0}, {"FSK 6", 6}, {"FSK 12", 12}, {"FSK 16", 16}, {"FSK 18", 18}},
		certs:  map[string]int{"0": 0, "6": 6, "12": 12, "16": 16, "18": 18}},
	{Country: "FR", Name: "CNC / CSA",
		Levels: []RatingLevel{{"TP", 0}, {"10", 10}, {"12", 12}, {"16", 16}, {"18", 18}},
		certs: map[string]int{"U": 0, "TP": 0, "10": 10, "12": 12, "16": 16, "18": 18,
			"-10": 10, "-12": 12, "-16": 16, "-18": 18}},
	{Country: "BE", Name: "Kijkwijzer", Levels: kijkwijzerLevels,
		certs: map[string]int{"AL": 0, "KT": 0, "6": 6, "9": 9, "12": 12, "14": 14, "16": 16, "18": 18,
			"KNT": 16, "ENA": 16}},
}

// RatingSystems returns the supported rating systems (copies).
func RatingSystems() []RatingSystem {
	out := make([]RatingSystem, len(ratingSystems))
	for i, sys := range ratingSystems {
		sys.Levels = slices.Clone(sys.Levels)
		out[i] = sys
	}
	return out
}

// SupportedRatingCountry reports whether country (upper case, e.g. "NL")
// has a rating system.
func SupportedRatingCountry(country string) bool {
	_, ok := lookupSystem(country)
	return ok && country == strings.ToUpper(country)
}

// RatingAges returns every age a level of a supported system stands for,
// ascending: the valid stored ratings.
func RatingAges() []int {
	var out []int
	for _, sys := range ratingSystems {
		for _, l := range sys.Levels {
			if !slices.Contains(out, l.Age) {
				out = append(out, l.Age)
			}
		}
	}
	slices.Sort(out)
	return out
}

// ProfileAges returns the valid profile age limits: RatingAges without 0
// (only titles for all ages) and 18 (everything rated).
func ProfileAges() []int {
	return slices.DeleteFunc(RatingAges(), func(a int) bool { return a == 0 || a == 18 })
}

func lookupSystem(country string) (RatingSystem, bool) {
	for _, sys := range ratingSystems {
		if strings.EqualFold(sys.Country, country) {
			return sys, true
		}
	}
	return RatingSystem{}, false
}

// CertificationAge converts a certification of country (ISO 3166-1, e.g.
// "NL") to the age of its level. ok is false for unsupported countries and
// unknown or empty certifications.
func CertificationAge(country, certification string) (age int, ok bool) {
	sys, found := lookupSystem(country)
	if !found {
		return 0, false
	}
	age, ok = sys.certs[strings.ToUpper(strings.TrimSpace(certification))]
	return age, ok
}

// convert maps an age of another system to this one: the lowest level at
// or above it (the stricter choice), else the highest level.
func (sys RatingSystem) convert(age int) int {
	for _, l := range sys.Levels {
		if l.Age >= age {
			return l.Age
		}
	}
	return sys.Levels[len(sys.Levels)-1].Age
}

// ratingCountries returns the countries whose certifications are used for
// country, in order of preference: the country itself, then the fallback.
func ratingCountries(country string) []string {
	if strings.EqualFold(country, fallbackRatingCountry) {
		return []string{fallbackRatingCountry}
	}
	return []string{country, fallbackRatingCountry}
}

// systemAge converts certification cert of country from to an age of the
// rating system of country to.
func systemAge(to, from, cert string) (int, bool) {
	age, ok := CertificationAge(from, cert)
	if !ok || strings.EqualFold(to, from) {
		return age, ok
	}
	sys, found := lookupSystem(to)
	if !found {
		return 0, false
	}
	return sys.convert(age), true
}

type releaseDatesResponse struct {
	Results []struct {
		Country      string `json:"iso_3166_1"`
		ReleaseDates []struct {
			Certification string `json:"certification"`
			Type          int    `json:"type"`
		} `json:"release_dates"`
	} `json:"results"`
}

// releaseTheatrical is TMDB's release type for a theatrical release.
const releaseTheatrical = 3

// MovieRating fetches the age rating of a movie for the rating system of
// country from /movie/{id}/release_dates: that country's certification (of
// the theatrical release if it has one, else any other), else the US one
// converted to the country's system. nil if neither is usable.
func (c *Client) MovieRating(ctx context.Context, id int64, country string) (*int, error) {
	var r releaseDatesResponse
	if err := c.get(ctx, fmt.Sprintf("/movie/%d/release_dates", id), nil, &r); err != nil {
		return nil, err
	}
	for _, from := range ratingCountries(country) {
		for _, res := range r.Results {
			if !strings.EqualFold(res.Country, from) {
				continue
			}
			for _, theatricalOnly := range []bool{true, false} {
				for _, d := range res.ReleaseDates {
					if theatricalOnly && d.Type != releaseTheatrical {
						continue
					}
					if age, ok := systemAge(country, from, d.Certification); ok {
						return &age, nil
					}
				}
			}
		}
	}
	return nil, nil
}

type contentRatingsResponse struct {
	Results []struct {
		Country string `json:"iso_3166_1"`
		Rating  string `json:"rating"`
	} `json:"results"`
}

// TVRating fetches the age rating of a series for the rating system of
// country from /tv/{id}/content_ratings: that country's rating, else the
// US one converted to the country's system. nil if neither is usable.
func (c *Client) TVRating(ctx context.Context, id int64, country string) (*int, error) {
	var r contentRatingsResponse
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/content_ratings", id), nil, &r); err != nil {
		return nil, err
	}
	for _, from := range ratingCountries(country) {
		for _, res := range r.Results {
			if !strings.EqualFold(res.Country, from) {
				continue
			}
			if age, ok := systemAge(country, from, res.Rating); ok {
				return &age, nil
			}
		}
	}
	return nil, nil
}

// fetchRating looks up the rating of a movie (kind "movie") or series
// ("tv"). A 404 or a usable-but-empty answer gives nil without error;
// only errors after which continuing is pointless (no key, cancelled,
// unauthorised) are returned. Other failures also give nil, so the item is
// still stored and BackfillRatings tries again later.
func (m *Matcher) fetchRating(ctx context.Context, kind string, tmdbID int64) (*int, error) {
	var r *int
	var err error
	country := m.ratingCountry()
	if kind == "movie" {
		r, err = m.c.MovieRating(ctx, tmdbID, country)
	} else {
		r, err = m.c.TVRating(ctx, tmdbID, country)
	}
	if err != nil {
		if fatal(err) {
			return nil, err
		}
		return nil, nil
	}
	return r, nil
}

// BackfillLimit is the most age ratings one BackfillRatings call should
// look up (what the callers pass): enough to fill in a whole library after
// an upgrade in one enrichment run, at TMDB's rate limit within minutes.
const BackfillLimit = 2000

// backfillBatchSize is how many unrated items BackfillRatings reads at a time;
// the Matcher's lock is released between batches, so a manual match does
// not wait for the whole backfill.
const backfillBatchSize = 50

type unrated struct {
	id, tmdbID int64
	kind       string
}

// BackfillRatings looks up the age rating of matched movies and series
// that have none yet, at most limit per call, in order of id, in batches
// of 50 while items remain. It remembers (in memory) the highest id it
// tried, so consecutive calls move on through the items instead of
// retrying the same ones; after a call that reaches the end it starts from
// the beginning again. Returns how many items it looked up.
func (m *Matcher) BackfillRatings(ctx context.Context, limit int) (int, error) {
	done := 0
	for done < limit {
		n, more, err := m.backfillBatch(ctx, min(backfillBatchSize, limit-done))
		done += n
		if err != nil || !more {
			return done, err
		}
		if err := ctx.Err(); err != nil {
			return done, err
		}
	}
	return done, nil
}

// backfillBatch looks up at most size unrated items after backfillAfter.
// more is false once the end has been reached (backfillAfter is then reset).
func (m *Matcher) backfillBatch(ctx context.Context, size int) (done int, more bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.c.HasKey() {
		return 0, false, ErrNoKey
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND rating IS NULL AND id > ?
		ORDER BY id LIMIT ?`, m.backfillAfter, size)
	if err != nil {
		return 0, false, fmt.Errorf("look up unrated items: %w", err)
	}
	var items []unrated
	for rows.Next() {
		var u unrated
		if err := rows.Scan(&u.id, &u.kind, &u.tmdbID); err != nil {
			rows.Close()
			return 0, false, err
		}
		items = append(items, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	full := len(items) == size
	if !full {
		m.backfillAfter = 0 // reached the end: the next call starts over
	}

	for _, it := range items {
		kind := "movie"
		if it.kind == "series" {
			kind = "tv"
		}
		r, err := m.fetchRating(ctx, kind, it.tmdbID)
		if err != nil {
			return done, false, err
		}
		done++
		if full {
			m.backfillAfter = it.id
		}
		if r == nil {
			continue
		}
		// Only if the item still has this match and no rating.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET rating = ? WHERE id = ? AND tmdb_id = ? AND rating IS NULL`,
			*r, it.id, it.tmdbID); err != nil {
			return done, false, fmt.Errorf("store rating: %w", err)
		}
	}
	return done, full, nil
}

// RefetchRatings looks up the age rating of every matched movie and
// series again, for the current rating country (after it changed), in
// order of id and in batches of 50 (the Matcher's lock is released
// between batches). The TMDB rating is replaced, also by none when the
// new country has no usable certification or the lookup failed (the
// backfill then tries again); manual ratings (rating_override) stay. It
// reports its progress like EnrichPending. Returns how many items it
// looked up.
func (m *Matcher) RefetchRatings(ctx context.Context) (int, error) {
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count matched items: %w", err)
	}
	m.setProgress(func() { m.progDone, m.progTotal, m.progRunning = 0, total, true })
	defer m.setProgress(func() { m.progRunning = false })
	done := 0
	var after int64
	for {
		n, last, err := m.refetchBatch(ctx, after)
		done += n
		if err != nil || n == 0 {
			return done, err
		}
		after = last
		if err := ctx.Err(); err != nil {
			return done, err
		}
	}
}

// refetchBatch looks up the ratings of at most backfillBatchSize matched
// items after id after; last is the highest id looked up.
func (m *Matcher) refetchBatch(ctx context.Context, after int64) (done int, last int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.c.HasKey() {
		return 0, 0, ErrNoKey
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND id > ?
		ORDER BY id LIMIT ?`, after, backfillBatchSize)
	if err != nil {
		return 0, 0, fmt.Errorf("look up matched items: %w", err)
	}
	var items []unrated
	for rows.Next() {
		var u unrated
		if err := rows.Scan(&u.id, &u.kind, &u.tmdbID); err != nil {
			rows.Close()
			return 0, 0, err
		}
		items = append(items, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	for _, it := range items {
		kind := "movie"
		if it.kind == "series" {
			kind = "tv"
		}
		r, err := m.fetchRating(ctx, kind, it.tmdbID)
		if err != nil {
			return done, last, err
		}
		// Only if the item still has this match.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET rating = ? WHERE id = ? AND tmdb_id = ?`,
			nullRating(r), it.id, it.tmdbID); err != nil {
			return done, last, fmt.Errorf("store rating: %w", err)
		}
		done++
		last = it.id
		m.setProgress(func() { m.progDone++ })
	}
	return done, last, nil
}

// nullRating turns a rating into a database value.
func nullRating(r *int) sql.NullInt64 {
	if r == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*r), Valid: true}
}
