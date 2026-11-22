package tmdb

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// nlAges maps Dutch (Kijkwijzer) certifications to ages.
var nlAges = map[string]int{"AL": 0, "6": 6, "9": 9, "12": 12, "14": 14, "16": 16, "18": 18}

// usAges maps US (MPA and TV Parental Guidelines) certifications to the
// nearest Kijkwijzer age.
var usAges = map[string]int{
	"G": 0, "PG": 6, "PG-13": 12, "R": 16, "NC-17": 18,
	"TV-Y": 0, "TV-Y7": 6, "TV-G": 0, "TV-PG": 9, "TV-14": 14, "TV-MA": 16,
}

// ratingCountries are the countries whose certifications are used, in
// order of preference.
var ratingCountries = []string{"NL", "US"}

// Kijkwijzer converts a certification of country (ISO 3166-1, "NL" or
// "US") to a Kijkwijzer age (0 = AL, 6, 9, 12, 14, 16, 18). ok is false for
// other countries and unknown or empty certifications.
func Kijkwijzer(country, certification string) (age int, ok bool) {
	cert := strings.ToUpper(strings.TrimSpace(certification))
	switch strings.ToUpper(country) {
	case "NL":
		age, ok = nlAges[cert]
	case "US":
		age, ok = usAges[cert]
	}
	return age, ok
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

// MovieRating fetches the age rating of a movie from /movie/{id}/release_dates:
// the Dutch certification (of the theatrical release if it has one, else
// any other), else the US one mapped to Kijkwijzer ages. nil if neither
// is usable.
func (c *Client) MovieRating(ctx context.Context, id int64) (*int, error) {
	var r releaseDatesResponse
	if err := c.get(ctx, fmt.Sprintf("/movie/%d/release_dates", id), nil, &r); err != nil {
		return nil, err
	}
	for _, country := range ratingCountries {
		for _, res := range r.Results {
			if !strings.EqualFold(res.Country, country) {
				continue
			}
			for _, theatricalOnly := range []bool{true, false} {
				for _, d := range res.ReleaseDates {
					if theatricalOnly && d.Type != releaseTheatrical {
						continue
					}
					if age, ok := Kijkwijzer(country, d.Certification); ok {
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

// TVRating fetches the age rating of a series from /tv/{id}/content_ratings:
// the Dutch rating, else the US one mapped to Kijkwijzer ages. nil if
// neither is usable.
func (c *Client) TVRating(ctx context.Context, id int64) (*int, error) {
	var r contentRatingsResponse
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/content_ratings", id), nil, &r); err != nil {
		return nil, err
	}
	for _, country := range ratingCountries {
		for _, res := range r.Results {
			if !strings.EqualFold(res.Country, country) {
				continue
			}
			if age, ok := Kijkwijzer(country, res.Rating); ok {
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
	if kind == "movie" {
		r, err = m.c.MovieRating(ctx, tmdbID)
	} else {
		r, err = m.c.TVRating(ctx, tmdbID)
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

// nullRating turns a rating into a database value.
func nullRating(r *int) sql.NullInt64 {
	if r == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*r), Valid: true}
}
