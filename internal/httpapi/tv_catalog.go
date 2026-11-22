package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/catalog"
)

func profileID(r *http.Request) int64 {
	p, _ := auth.ProfileFromContext(r.Context())
	return p.ID
}

func (a *API) catalogError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, catalog.ErrInvalidQuery), errors.Is(err, catalog.ErrInvalidProgress),
		errors.Is(err, catalog.ErrNotPlayable):
		writeError(w, http.StatusBadRequest, err.Error())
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

// listItems: GET /api/v1/items?kind=film|serie&filter=alle|nietGezien&genre=&sort=recent|titel&offset=&limit=
// genre wordt geaccepteerd maar heeft nog geen werking (genres worden niet opgeslagen).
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
		writeError(w, http.StatusBadRequest, "offset en limit moeten getallen zijn")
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
	writeJSON(w, http.StatusOK, d)
}

func (a *API) search(w http.ResponseWriter, r *http.Request) {
	items, err := a.catalog.Search(r.Context(), profileID(r), r.URL.Query().Get("q"))
	if err != nil {
		a.catalogError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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
// sessionId?}; vanaf 90 % is het item gezien en verdwijnt het uit verder
// kijken. Met sessionId (van dit apparaat en profiel) telt het ook als
// keepalive voor die afspeelsessie.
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

// image: GET /api/v1/images/{key}?size= zonder authenticatie (sleutels zijn
// 128 bits willekeur). size wordt (nog) genegeerd: er is één formaat.
// nosniff en CSP sandbox zorgen dat ook een SVG met script nooit als
// pagina van dit adres kan draaien.
func (a *API) image(w http.ResponseWriter, r *http.Request) {
	p, ok := a.cfg.Images.Path(r.PathValue("key"))
	if !ok {
		writeError(w, http.StatusNotFound, "afbeelding niet gevonden")
		return
	}
	ct, ok := imageTypes[strings.ToLower(filepath.Ext(p))]
	if !ok {
		writeError(w, http.StatusNotFound, "afbeelding niet gevonden")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeError(w, http.StatusNotFound, "afbeelding niet gevonden")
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
	h.Set("Cache-Control", "max-age=86400")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}
