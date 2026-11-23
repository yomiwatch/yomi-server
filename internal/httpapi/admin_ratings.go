package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// Age ratings by country: the setting rating_country picks whose
// certifications TMDB ratings come from and which labels the admin UI
// shows (GET /rating-systems). Items and profiles store ages, so they
// stay valid when the country changes.

const settingRatingCountry = "rating_country"

// RatingCountry returns the rating country (ISO 3166-1, e.g. "NL"):
// the stored setting, else tmdb.DefaultRatingCountry. tmdb.Matcher reads
// it through SetRatingCountry.
func (a *API) RatingCountry() string {
	return a.ratingCountry(context.Background())
}

func (a *API) ratingCountry(ctx context.Context) string {
	if c := a.setting(ctx, settingRatingCountry); tmdb.SupportedRatingCountry(c) {
		return c
	}
	return tmdb.DefaultRatingCountry
}

// listRatingSystems: GET /rating-systems lists the supported countries
// with their labels and the age each stands for.
func (a *API) listRatingSystems(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, tmdb.RatingSystems())
}

// agesText lists ages for an error message: "0, 6, 7 or 18".
func agesText(ages []int) string {
	s := make([]string, len(ages))
	for i, a := range ages {
		s[i] = strconv.Itoa(a)
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}

// settingRatingRefetch holds the marker of a re-fetch of ratings that is
// not finished: {country, after} (resume after item id after). Set when
// the country changes (and by migration v7), updated after every batch and
// removed when the re-fetch is done, so an interrupted one (restart, no
// key, TMDB unreachable) resumes; see ResumeRatingRefetch.
const settingRatingRefetch = "rating_refetch"

// resumeTestHook, when set, runs in ResumeRatingRefetch after the marker
// has been read (tests).
var resumeTestHook func()

type refetchMarker struct {
	Country string `json:"country"`
	After   int64  `json:"after"`
}

// ResumeRatingRefetch continues an unfinished re-fetch of ratings (see
// settingRatingRefetch) in the background, unless one is running. A marker
// for another country than the current one starts over. Called at
// startup, after an enrichment and when a TMDB key is set. The decision is
// made under refetchMu, so it cannot replace a re-fetch that a country
// change starts meanwhile.
func (a *API) ResumeRatingRefetch() {
	if a.cfg.Matcher == nil {
		return
	}
	a.refetchMu.Lock()
	defer a.refetchMu.Unlock()
	if a.refetchCancel != nil {
		return
	}
	ctx := context.Background()
	raw := a.setting(ctx, settingRatingRefetch)
	if raw == "" {
		return
	}
	cur := a.ratingCountry(ctx)
	var m refetchMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m.Country != cur {
		m = refetchMarker{Country: cur}
	}
	if resumeTestHook != nil {
		resumeTestHook()
	}
	a.startRefetchLocked(m)
}

// restartRatingRefetch starts looking up all ratings again for the rating
// country as stored now (after it changed), replacing a running re-fetch.
func (a *API) restartRatingRefetch() {
	if a.cfg.Matcher == nil {
		return
	}
	a.refetchMu.Lock()
	defer a.refetchMu.Unlock()
	a.startRefetchLocked(refetchMarker{Country: a.ratingCountry(context.Background())})
}

// startRefetchLocked starts looking up the TMDB ratings of the matched
// titles after m.After again in the background, for m.Country; a re-fetch
// that is still running is stopped first and its marker replaced.
// Playback that is no longer allowed afterwards stops. refetchMu is held.
func (a *API) startRefetchLocked(m refetchMarker) {
	ctx, cancel := context.WithCancel(a.bgContext())
	if a.refetchCancel != nil {
		a.refetchCancel()
	}
	a.refetchCancel = cancel
	a.refetchGen++
	gen := a.refetchGen
	if err := a.writeRefetchMarker(&m); err != nil {
		a.log.Warn("storing the rating re-fetch marker failed", "err", err)
	}
	// save stores the marker, unless a newer re-fetch has taken over.
	save := func(mk *refetchMarker) error {
		a.refetchMu.Lock()
		defer a.refetchMu.Unlock()
		if a.refetchGen != gen {
			return nil
		}
		return a.writeRefetchMarker(mk)
	}
	a.background(func(context.Context) {
		defer func() {
			a.refetchMu.Lock()
			if a.refetchGen == gen {
				a.refetchCancel = nil
			}
			a.refetchMu.Unlock()
			cancel()
		}()
		n, err := a.cfg.Matcher.RefetchRatings(ctx, m.After, func(after int64) error {
			return save(&refetchMarker{Country: m.Country, After: after})
		})
		switch {
		case ctx.Err() != nil: // replaced by a newer re-fetch, or the server stops
			return
		case errors.Is(err, tmdb.ErrNoKey):
			a.log.Info("no TMDB key: age ratings are looked up again once there is one")
		case err != nil:
			a.log.Warn("looking up age ratings again failed; it continues later", "err", err)
		default:
			if err := save(nil); err != nil {
				a.log.Warn("removing the rating re-fetch marker failed", "err", err)
			}
			a.log.Info("age ratings looked up again", "country", m.Country, "items", n)
		}
		a.stopDisallowedPlays(ctx)
	})
}

// writeRefetchMarker stores m, or removes the marker when m is nil.
func (a *API) writeRefetchMarker(m *refetchMarker) error {
	ctx := context.WithoutCancel(a.bgContext())
	if m == nil {
		_, err := a.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, settingRatingRefetch)
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return a.setSetting(ctx, settingRatingRefetch, string(b))
}

// setupLanguage is the language of the first start ("nl" or "en"), as the
// admin UI picks it: the given language, else the browser's
// (Accept-Language); Dutch when it starts with "nl", else English.
func setupLanguage(given string, r *http.Request) string {
	l := strings.TrimSpace(given)
	if l == "" {
		l = r.Header.Get("Accept-Language")
		if i := strings.IndexAny(l, ",;"); i >= 0 {
			l = l[:i]
		}
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "nl") {
		return "nl"
	}
	return "en"
}

// applySetupLanguage sets what follows from the language of the first
// start: the rating country (nl: NL, en: US) and the name of the default
// household ("Thuis" or "Home"; only while it still has the name the
// database gave it).
func (a *API) applySetupLanguage(ctx context.Context, lang string) error {
	country, household := "US", "Home"
	if lang == "nl" {
		country, household = "NL", "Thuis"
	}
	if err := a.setSetting(ctx, settingRatingCountry, country); err != nil {
		return err
	}
	_, err := a.db.ExecContext(ctx, `UPDATE households SET name = ? WHERE id = 1 AND name = 'Home'`, household)
	return err
}
