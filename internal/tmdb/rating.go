package tmdb

import (
	"context"
	"database/sql"
	"errors"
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
// stored one. Setup stores one; servers set up before the setting got NL
// stored by a database migration (version 14).
const DefaultRatingCountry = "US"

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
			"KNT": 16, "ENA": 16, "EA": 0,
			// TMDB's combined legacy labels: "kinderen toegelaten / enfants admis"
			// and "kinderen niet toegelaten / enfants non admis".
			"KT/EA": 0, "KNT/ENA": 16}},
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

// RatingSystemOf returns the rating system of country (a copy); ok is false
// for an unsupported country.
func RatingSystemOf(country string) (RatingSystem, bool) {
	sys, ok := lookupSystem(country)
	if !ok {
		return RatingSystem{}, false
	}
	sys.Levels = slices.Clone(sys.Levels)
	return sys, true
}

// LimitAges returns the age limits a profile can get under the system of
// country, as the admin UI offers them: the ages of its levels between the
// lowest (only titles for all ages) and the highest (no limit at all).
// Ascending; nil for an unsupported country.
func LimitAges(country string) []int {
	sys, ok := lookupSystem(country)
	if !ok {
		return nil
	}
	var ages []int
	for _, l := range sys.Levels {
		if !slices.Contains(ages, l.Age) {
			ages = append(ages, l.Age)
		}
	}
	slices.Sort(ages)
	if len(ages) < 3 {
		return []int{}
	}
	return ages[1 : len(ages)-1]
}

// RatingLabel returns the label of age in the system of country: the
// label(s) of that age, else of the nearest lower age that has one (a rating
// set under another country), joined with " / ". "" for an unsupported
// country or an age below every level.
func RatingLabel(country string, age int) string {
	sys, ok := lookupSystem(country)
	if !ok {
		return ""
	}
	at := -1
	for _, l := range sys.Levels {
		if l.Age <= age && l.Age > at {
			at = l.Age
		}
	}
	var labels []string
	for _, l := range sys.Levels {
		if l.Age == at && !slices.Contains(labels, l.Label) {
			labels = append(labels, l.Label)
		}
	}
	return strings.Join(labels, " / ")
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
	// Upper case without spaces: "kt / ea" is "KT/EA".
	age, ok = sys.certs[strings.ToUpper(strings.Join(strings.Fields(certification), ""))]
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
	r, _, err := m.lookupRating(ctx, kind, tmdbID)
	return r, err
}

// lookupRating is fetchRating that also reports whether the lookup failed
// without an answer (transient: a transport error, 5xx or timeout), so r
// says nothing about the item.
func (m *Matcher) lookupRating(ctx context.Context, kind string, tmdbID int64) (r *int, transient bool, err error) {
	country := m.ratingCountry()
	if kind == "movie" {
		r, err = m.c.MovieRating(ctx, tmdbID, country)
	} else {
		r, err = m.c.TVRating(ctx, tmdbID, country)
	}
	switch {
	case err == nil:
		return r, false, nil
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		return nil, true, nil // this request timed out, not the caller's context
	case fatal(err):
		return nil, false, err
	case IsNotFound(err):
		return nil, false, nil
	default:
		return nil, true, nil
	}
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

// ErrRefetchIncomplete is returned by RefetchRatings when some lookups
// failed without an answer; they are in the failed list of the saved
// resume point, so a later call retries them.
var ErrRefetchIncomplete = errors.New("some age ratings could not be looked up; they are retried later")

// RefetchRatings looks up the age rating of the matched movies and series
// of retry and with an id above after again, for the current rating
// country (after it changed), in order of id (the Matcher's lock is held
// per item). The TMDB rating is replaced, also by none when TMDB answers
// without a usable certification; a lookup that fails without an answer
// keeps the old rating and goes into the failed list. Manual ratings
// (rating_override) stay. save is called with the resume point and the
// failed items (see Matcher.refetch). Its progress is RefetchProgress.
// Returns how many items it looked up; ErrRefetchIncomplete when lookups
// failed.
func (m *Matcher) RefetchRatings(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error) {
	return m.refetch(ctx, after, retry, save, &m.ratingProg, func(ctx context.Context, it unrated) (bool, error) {
		r, transient, err := m.lookupRating(ctx, tmdbKind(it.kind), it.tmdbID)
		if err != nil || transient {
			return transient, err
		}
		// Only if the item still has this match.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET rating = ? WHERE id = ? AND tmdb_id = ?`,
			nullRating(r), it.id, it.tmdbID); err != nil {
			return false, fmt.Errorf("store rating: %w", err)
		}
		return false, nil
	}, ErrRefetchIncomplete)
}

// RefetchProgress reports the current (or last) RefetchRatings run: done
// of total items, and whether it is still running.
func (m *Matcher) RefetchProgress() (done, total int, running bool) {
	m.progMu.Lock()
	defer m.progMu.Unlock()
	return m.ratingProg.done, m.ratingProg.total, m.ratingProg.running
}

// nullRating turns a rating into a database value.
func nullRating(r *int) sql.NullInt64 {
	if r == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*r), Valid: true}
}
