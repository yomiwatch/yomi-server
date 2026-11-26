package httpapi

import (
	"context"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// The metadata language (setting metadata_language, TMDB format like
// "nl-NL") is the language of titles, overviews and logos from TMDB; it is
// separate from the admin screen's language. English fills in what is
// missing (see tmdb.Client.SetLanguage).

const (
	settingMetadataLanguage = "metadata_language"
	// settingMetadataRefetch holds the marker of a re-fetch of the texts
	// that is not finished: {language, after, failed}; see refetchJob.
	settingMetadataRefetch = "metadata_refetch"
)

// MetadataLanguage returns the metadata language: the stored setting, else
// tmdb.DefaultLanguage (none stored; see db migration v14). tmdb.Client
// reads it through SetLanguage, for every lookup, so it is read from the
// database once and cached; storing it (PUT /settings, POST /setup) calls
// forgetMetadataLanguage.
func (a *API) MetadataLanguage() string {
	a.metaLangMu.Lock()
	defer a.metaLangMu.Unlock()
	if a.metaLang == "" {
		a.metaLang = a.metadataLanguage(context.Background())
	}
	return a.metaLang
}

// forgetMetadataLanguage drops the cached metadata language, after it was
// stored.
func (a *API) forgetMetadataLanguage() {
	a.metaLangMu.Lock()
	a.metaLang = ""
	a.metaLangMu.Unlock()
}

func (a *API) metadataLanguage(ctx context.Context) string {
	if l := a.setting(ctx, settingMetadataLanguage); tmdb.ValidLanguage(l) {
		return l
	}
	return tmdb.DefaultLanguage
}

// newMetadataRefetch is the re-fetch of titles, overviews, posters and
// logos after the metadata language changed.
func newMetadataRefetch(a *API) *refetchJob {
	return &refetchJob{a: a, key: settingMetadataRefetch, field: "language", what: "titles and descriptions",
		current: a.metadataLanguage,
		run: func(ctx context.Context, after int64, retry []int64, save func(int64, []int64) error) (int, error) {
			return a.cfg.Matcher.RefetchMetadata(ctx, after, retry, save)
		},
	}
}

// ResumeMetadataRefetch continues an unfinished re-fetch of the texts in
// the background, unless one is running. Called at startup, after an
// enrichment and when a TMDB key is set.
func (a *API) ResumeMetadataRefetch() { a.metadataRefetch.resume() }

// ResumeRefetches continues unfinished re-fetches of age ratings and of
// texts in the background.
func (a *API) ResumeRefetches() {
	a.ResumeRatingRefetch()
	a.ResumeMetadataRefetch()
}

// restartMetadataRefetch fetches all texts again for the metadata
// language as stored now (after it changed), replacing a running re-fetch.
func (a *API) restartMetadataRefetch() { a.metadataRefetch.restart() }
