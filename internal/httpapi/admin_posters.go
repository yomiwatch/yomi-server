package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// searchPosterPath is where the admin screen loads the poster of a TMDB
// search result (tmdbPoster).
const searchPosterPath = "/admin/api/v1/tmdb/posters/"

// tmdbPosterFile is the file name of a TMDB image path ("/abc123.jpg"
// without the slash): nothing else is passed on, so the route cannot be
// pointed at another URL.
var tmdbPosterFile = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}\.(jpg|png|webp)$`)

const maxSearchPoster = 2 << 20 // a w185 poster is tens of KB

// posterClient fetches search posters: no redirects (the URL is TMDB's,
// and stays it), and a time limit.
var posterClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// searchPosterURL is the posterUrl of a search result with TMDB path p:
// through tmdbPoster, so the admin screen loads no image from another site
// (its CSP allows only its own); "" for a path tmdbPoster would refuse.
func searchPosterURL(p string) string {
	file := strings.TrimPrefix(p, "/")
	if !tmdbPosterFile.MatchString(file) {
		return ""
	}
	return searchPosterPath + file
}

// tmdbPoster: GET /tmdb/posters/{file} passes the poster of a search
// result on from TMDB (size searchPosterSize). Not stored: the search
// dialog only shows it once.
func (a *API) tmdbPoster(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if a.cfg.Search == nil || !tmdbPosterFile.MatchString(file) {
		writeError(w, http.StatusNotFound, apierr.CodeImageNotFound, "image not found")
		return
	}
	ct := imageTypes[file[strings.LastIndexByte(file, '.'):]]
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Search.ImageURL(searchPosterSize, "/"+file), nil)
	if err != nil {
		a.internal(w, err)
		return
	}
	resp, err := posterClient.Do(req)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			a.log.Warn("TMDB poster failed", "file", file, "err", err)
		}
		writeError(w, http.StatusBadGateway, apierr.CodeTMDBFailed, "TMDB did not send the poster")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeError(w, http.StatusNotFound, apierr.CodeImageNotFound, "image not found")
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchPoster+1))
	if err != nil || len(data) > maxSearchPoster {
		writeError(w, http.StatusBadGateway, apierr.CodeTMDBFailed, "TMDB did not send the poster")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Write(data)
}
