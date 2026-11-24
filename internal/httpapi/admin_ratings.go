package httpapi

import (
	"context"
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
// not finished: {country, after, failed}; see refetchJob. Set when the country
// changes (and by migration v7).
const settingRatingRefetch = "rating_refetch"

// newRatingRefetch is the re-fetch of the age ratings after the rating
// country changed. Playback that is no longer allowed afterwards stops.
func newRatingRefetch(a *API) *refetchJob {
	return &refetchJob{a: a, key: settingRatingRefetch, field: "country", what: "age ratings",
		current: a.ratingCountry,
		run: func(ctx context.Context, after int64, retry []int64, save func(int64, []int64) error) (int, error) {
			return a.cfg.Matcher.RefetchRatings(ctx, after, retry, save)
		},
		finished: a.stopDisallowedPlays,
	}
}

// ResumeRatingRefetch continues an unfinished re-fetch of ratings in the
// background, unless one is running. Called at startup, after an
// enrichment and when a TMDB key is set.
func (a *API) ResumeRatingRefetch() { a.ratingRefetch.resume() }

// restartRatingRefetch starts looking up all ratings again for the rating
// country as stored now (after it changed), replacing a running re-fetch.
func (a *API) restartRatingRefetch() { a.ratingRefetch.restart() }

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

// setupChoice is what POST /setup chose explicitly (validated; "": not
// chosen).
type setupChoice struct {
	metadataLanguage, ratingCountry string
}

// applySetupLanguage sets what follows from the language of the first
// start: the rating country (nl: NL, en: US) and the metadata language
// (nl: nl-NL, en: en-US), unless chosen, and the name of the default
// household ("Thuis" or "Home"; only while it still has the name the
// database gave it).
func (a *API) applySetupLanguage(ctx context.Context, lang string, choice setupChoice) error {
	country, metadata, household := "US", "en-US", "Home"
	if lang == "nl" {
		country, metadata, household = "NL", "nl-NL", "Thuis"
	}
	if choice.ratingCountry != "" {
		country = choice.ratingCountry
	}
	if choice.metadataLanguage != "" {
		metadata = choice.metadataLanguage
	}
	if err := a.setSetting(ctx, settingRatingCountry, country); err != nil {
		return err
	}
	if err := a.setSetting(ctx, settingMetadataLanguage, metadata); err != nil {
		return err
	}
	a.forgetMetadataLanguage()
	_, err := a.db.ExecContext(ctx, `UPDATE households SET name = ? WHERE id = 1 AND name = 'Home'`, household)
	return err
}
