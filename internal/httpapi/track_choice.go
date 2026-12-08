package httpapi

import (
	"context"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/trackpref"
)

// resolvedTracks is "tracks" on the detail of a playable item: the audio and
// subtitle track the server plays when the client does not choose, and
// whether they come from a per-title choice or the profile's defaults.
type resolvedTracks struct {
	AudioIndex    int    `json:"audioIndex"`
	SubtitleIndex *int   `json:"subtitleIndex"` // null = none
	Source        string `json:"source"`        // "title" or "profile"
}

// detailTracks resolves the tracks of d for the profile; nil for an item
// without a playable file (series, season, or a file with a problem), whose
// Audio is nil (catalog.Tracks always returns a non-nil list).
func (a *API) detailTracks(ctx context.Context, profileID int64, d catalog.Detail) (*resolvedTracks, error) {
	if d.Audio == nil || d.Kind != "movie" && d.Kind != "episode" {
		return nil, nil
	}
	pref, source, err := a.tracks.Pref(ctx, profileID, d.ID)
	if err != nil {
		return nil, err
	}
	c := trackpref.Resolve(d.Audio, d.Subtitles, pref)
	t := &resolvedTracks{AudioIndex: c.AudioIndex, Source: source}
	if c.SubtitleIndex >= 0 {
		sub := c.SubtitleIndex
		t.SubtitleIndex = &sub
	}
	return t, nil
}

// trackChoiceItem returns the item id of a track-choice request, after
// checking that the profile may see the item (404 item_not_found otherwise).
func (a *API) trackChoiceItem(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	allowed, err := a.catalog.Allowed(r.Context(), profileID(r), id)
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	if !allowed {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found")
		return 0, false
	}
	return id, true
}

// putTrackChoice: PUT /api/v1/items/{id}/track-choice {audioLanguage,
// subtitleLanguage}; stores the profile's languages for the item's title
// (the movie, or the series of a season or episode). Each is "" (original
// audio; no subtitles) or an ISO 639-1 code.
func (a *API) putTrackChoice(w http.ResponseWriter, r *http.Request) {
	id, ok := a.trackChoiceItem(w, r)
	if !ok {
		return
	}
	var body struct {
		AudioLanguage    string `json:"audioLanguage"`
		SubtitleLanguage string `json:"subtitleLanguage"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.AudioLanguage != "" && !validLanguage(body.AudioLanguage) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidAudioLanguage, "audioLanguage must be a 2-letter language code, or empty for the original audio")
		return
	}
	if body.SubtitleLanguage != "" && !validLanguage(body.SubtitleLanguage) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidSubtitleLanguage, "subtitleLanguage must be a 2-letter language code, or empty for no subtitles")
		return
	}
	if err := a.tracks.SetChoice(r.Context(), profileID(r), id, body.AudioLanguage, body.SubtitleLanguage); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteTrackChoice: DELETE /api/v1/items/{id}/track-choice; the profile's
// defaults apply to the title again (idempotent).
func (a *API) deleteTrackChoice(w http.ResponseWriter, r *http.Request) {
	id, ok := a.trackChoiceItem(w, r)
	if !ok {
		return
	}
	if err := a.tracks.ClearChoice(r.Context(), profileID(r), id); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
