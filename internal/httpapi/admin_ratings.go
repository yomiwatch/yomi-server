package httpapi

import (
	"context"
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

// refetchRatings starts looking up the TMDB ratings of all matched titles
// again in the background, for the current rating country; a re-fetch
// that is still running is stopped first. Playback that is no longer
// allowed afterwards stops.
func (a *API) refetchRatings() {
	if a.cfg.Matcher == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.bgContext())
	a.mu.Lock()
	if a.refetchCancel != nil {
		a.refetchCancel()
	}
	a.refetchCancel = cancel
	a.mu.Unlock()
	a.background(func(context.Context) {
		defer cancel()
		n, err := a.cfg.Matcher.RefetchRatings(ctx)
		switch {
		case ctx.Err() != nil: // replaced by a newer re-fetch, or the server stops
			return
		case errors.Is(err, tmdb.ErrNoKey):
			a.log.Info("no TMDB key: age ratings are looked up once there is one")
		case err != nil:
			a.log.Warn("looking up age ratings for the new country failed", "err", err)
		default:
			a.log.Info("age ratings looked up for the new country", "items", n)
		}
		a.stopDisallowedPlays(ctx)
	})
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
