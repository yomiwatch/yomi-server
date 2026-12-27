package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

func profileID(r *http.Request) int64 {
	p, _ := auth.ProfileFromContext(r.Context())
	return p.ID
}

func (a *API) catalogError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, err.Error())
	case errors.Is(err, catalog.ErrInvalidQuery):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, err.Error())
	case errors.Is(err, catalog.ErrInvalidProgress):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidProgress, err.Error())
	case errors.Is(err, catalog.ErrNotPlayable):
		writeError(w, http.StatusBadRequest, apierr.CodeNotPlayable, err.Error())
	case errors.Is(err, catalog.ErrNotFavoritable):
		writeError(w, http.StatusBadRequest, apierr.CodeNotFavoritable, err.Error())
	default:
		a.internal(w, err)
	}
}

func (a *API) home(w http.ResponseWriter, r *http.Request) {
	h, err := a.catalog.Home(r.Context(), profileID(r))
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// screensaver: GET /api/v1/screensaver is the titles for the TV screensaver.
func (a *API) screensaver(w http.ResponseWriter, r *http.Request) {
	items, err := a.catalog.Screensaver(r.Context(), profileID(r))
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// listItems: GET /api/v1/items?kind=movie|series&filter=all|unwatched&genre=&sort=recent|title&offset=&limit=
// genre is accepted but has no effect yet (genres are not stored).
func (a *API) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	num := func(k string) (int, bool) {
		s := q.Get(k)
		if s == "" {
			return 0, true
		}
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 0
	}
	off, ok1 := num("offset")
	lim, ok2 := num("limit")
	if !ok1 || !ok2 {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidPaging, "offset and limit must be non-negative numbers")
		return
	}
	res, err := a.catalog.List(r.Context(), profileID(r), catalog.ListQuery{
		Kind: q.Get("kind"), Filter: q.Get("filter"), Genre: q.Get("genre"), Sort: q.Get("sort"),
		Offset: off, Limit: lim,
	})
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) itemDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := a.catalog.Detail(r.Context(), profileID(r), id)
	if err != nil {
		a.catalogError(w, err)
		return
	}
	// The rating's label in the server's rating country ("12", "PG-13"),
	// for the badge on the title page.
	label := ""
	if d.Rating != nil {
		label = tmdb.RatingLabel(a.ratingCountry(r.Context()), *d.Rating)
	}
	a.queueSegments(r.Context(), d.ID, d.Kind)
	tracks, err := a.detailTracks(r.Context(), profileID(r), d)
	if err != nil {
		a.catalogError(w, err)
		return
	}
	trailer, err := a.detailTrailer(r.Context(), d)
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		catalog.Detail
		RatingLabel string          `json:"ratingLabel,omitempty"`
		Tracks      *resolvedTracks `json:"tracks,omitempty"`
		Trailer     *trailerJSON    `json:"trailer,omitempty"`
	}{d, label, tracks, trailer})
}

func (a *API) search(w http.ResponseWriter, r *http.Request) {
	items, err := a.catalog.Search(r.Context(), profileID(r), r.URL.Query().Get("q"))
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// itemRelated: the rows under a movie's detail page, its collection and
// "More like this" (catalog.Related).
func (a *API) itemRelated(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rel, err := a.catalog.Related(r.Context(), profileID(r), id)
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

// collection: GET /api/v1/collections/{id}, a TMDB collection with the
// movies the profile may see (404 item_not_found when there are none).
func (a *API) collection(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := a.catalog.Collection(r.Context(), profileID(r), id)
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (a *API) favorites(w http.ResponseWriter, r *http.Request) {
	items, err := a.catalog.Favorites(r.Context(), profileID(r))
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) addFavorite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.catalog.AddFavorite(r.Context(), profileID(r), id); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) removeFavorite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.catalog.RemoveFavorite(r.Context(), profileID(r), id); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putProgress: PUT /api/v1/progress/{itemId} {positionS, durationS,
// sessionId?}; from 90 % on the item is watched and leaves continue
// watching. With sessionId (of this device and profile) it also counts as a
// keepalive for that playback session.
func (a *API) putProgress(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "itemId")
	if !ok {
		return
	}
	var body struct {
		PositionS float64 `json:"positionS"`
		DurationS float64 `json:"durationS"`
		SessionID string  `json:"sessionId"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := a.catalog.SaveProgress(r.Context(), profileID(r), id, body.PositionS, body.DurationS); err != nil {
		a.catalogError(w, err)
		return
	}
	if body.SessionID != "" {
		dev, _ := auth.DeviceFromContext(r.Context())
		if a.record(body.SessionID, dev.ID, profileID(r)) != nil {
			a.touchSession(body.SessionID)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

var imageTypes = map[string]string{
	".jpg":  "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

// image: GET /api/v1/images/{key}?w=<width> without authentication (keys
// are 128 random bits). With w (a positive integer) it serves the resized
// WebP version of that width, else the nearest larger one, else the
// original, then cached for only 5 minutes, as the versions may not be
// made yet (see images.Widths); without w (or with an invalid one), the
// original. nosniff and CSP sandbox make sure even an SVG with a script
// can never run as a page of this origin.
func (a *API) image(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	p, ok := a.cfg.Images.Path(key)
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeImageNotFound, "image not found")
		return
	}
	cache := "max-age=86400"
	if width, err := strconv.Atoi(r.URL.Query().Get("w")); err == nil && width > 0 {
		if vp, ok := a.cfg.Images.Variant(key, width); ok {
			p = vp
		} else {
			// The original instead: maybe its versions are not made yet.
			cache = "max-age=300"
		}
	}
	ct, ok := imageTypes[strings.ToLower(filepath.Ext(p))]
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeImageNotFound, "image not found")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeError(w, http.StatusNotFound, apierr.CodeImageNotFound, "image not found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		a.internal(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", cache)
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// putWatched: PUT /api/v1/watched/{itemId} {watched: true|false} marks a
// movie, episode, season or series (all its episodes) watched or not for
// the profile.
func (a *API) putWatched(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "itemId")
	if !ok {
		return
	}
	var body struct {
		Watched *bool `json:"watched"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Watched == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidJSON, "watched must be true or false")
		return
	}
	if err := a.catalog.SetWatched(r.Context(), profileID(r), id, *body.Watched); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteContinue: DELETE /api/v1/continue/{itemId} takes a title out of the
// profile's Continue watching row. The place is kept; playing it again
// brings it back. Hiding twice is fine.
func (a *API) deleteContinue(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "itemId")
	if !ok {
		return
	}
	if err := a.catalog.HideFromContinue(r.Context(), profileID(r), id); err != nil {
		a.catalogError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
