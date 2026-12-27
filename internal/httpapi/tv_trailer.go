package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/youtube"
)

// trailerJSON is Detail.trailer: where a movie's or series' trailer comes
// from. "youtube" is a promise: YouTube can still turn out not to give it.
type trailerJSON struct {
	Source string `json:"source"` // local or youtube
	// Autoplay: the title page may start it by itself (the trailers
	// setting "auto"); false: only with the Trailer button.
	Autoplay bool `json:"autoplay"`
}

// detailTrailer is the trailer of a title page: a trailer file first,
// else TMDB's YouTube trailer (matched to TMDB and not known to have
// none); nil for anything else, and always with trailers off.
func (a *API) detailTrailer(ctx context.Context, d catalog.Detail) (*trailerJSON, error) {
	mode := a.trailersMode(ctx)
	if d.Kind != "movie" && d.Kind != "series" || mode == trailersOff {
		return nil, nil
	}
	autoplay := mode == trailersAuto
	if ok, err := a.catalog.HasTrailerFile(ctx, d.ID); err != nil || ok {
		if ok {
			return &trailerJSON{Source: "local", Autoplay: autoplay}, nil
		}
		return nil, err
	}
	if !a.youTubeOn(ctx) {
		return nil, nil
	}
	t, err := a.catalog.TrailerTitle(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	if t.TMDBID == 0 || t.LookedUp && t.Key == "" {
		return nil, nil
	}
	return &trailerJSON{Source: "youtube", Autoplay: autoplay}, nil
}

// youTubeOn: YouTube trailers are available and trailers are on.
func (a *API) youTubeOn(ctx context.Context) bool {
	return a.cfg.Trailers != nil && a.trailersOn(ctx)
}

// itemTrailer: GET /api/v1/items/{id}/trailer. A trailer file answers
// {source: "local"} (the app plays it with POST /play {trailer: true});
// a YouTube trailer {source: "youtube", playlistUrl}: the stream the
// server relays, so the app plays it in its own player and never shows
// YouTube's (no ads). 404 trailer_unavailable without either, and with
// trailers off.
func (a *API) itemTrailer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if ok, err := a.catalog.Allowed(ctx, profileID(r), id); err != nil {
		a.internal(w, err)
		return
	} else if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found")
		return
	}
	if !a.trailersOn(ctx) {
		writeError(w, http.StatusNotFound, apierr.CodeTrailerUnavailable, "trailers are switched off on this server")
		return
	}
	if ok, err := a.catalog.HasTrailerFile(ctx, id); err != nil {
		a.internal(w, err)
		return
	} else if ok {
		writeJSON(w, http.StatusOK, map[string]string{"source": "local"})
		return
	}
	url, err := a.youTubeTrailer(ctx, id)
	if errors.Is(err, errNoTrailer) {
		writeError(w, http.StatusNotFound, apierr.CodeTrailerUnavailable, "this title has no trailer that can be played")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"source": "youtube", "playlistUrl": url})
}

var errNoTrailer = errors.New("no trailer")

// youTubeTrailer returns the relayed stream of the title's YouTube
// trailer, looking its key up at TMDB the first time; errNoTrailer when
// there is none or YouTube does not give it.
func (a *API) youTubeTrailer(ctx context.Context, itemID int64) (string, error) {
	if !a.youTubeOn(ctx) {
		return "", errNoTrailer
	}
	t, err := a.catalog.TrailerTitle(ctx, itemID)
	if errors.Is(err, catalog.ErrNotFound) {
		return "", errNoTrailer
	}
	if err != nil {
		return "", err
	}
	if t.TMDBID == 0 {
		return "", errNoTrailer
	}
	if !t.LookedUp {
		key, err := a.cfg.Trailers.Key(ctx, t.Kind, t.TMDBID)
		if err != nil {
			a.log.Info("looking up the trailer at TMDB failed", "item", itemID, "err", err)
			return "", errNoTrailer // asked again next time
		}
		if err := a.catalog.SetTrailerKey(ctx, itemID, key); err != nil {
			return "", err
		}
		t.Key = key
	}
	if t.Key == "" {
		return "", errNoTrailer
	}
	master, err := a.cfg.Trailers.HLS(ctx, t.Key)
	if err != nil {
		var ye *youtube.Error
		reason := ""
		if errors.As(err, &ye) {
			reason = ye.Reason
		}
		a.log.Info("YouTube did not give the trailer", "item", itemID, "key", t.Key, "reason", reason, "err", err)
		return "", errNoTrailer
	}
	return a.cfg.Trailers.Relay.Start(master), nil
}
