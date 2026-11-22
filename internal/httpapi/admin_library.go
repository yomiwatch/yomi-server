package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

type libraryJSON struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Path      string   `json:"path"`
	ItemCount int      `json:"itemCount"`
	Scanning  bool     `json:"scanning"`
	Progress  *float64 `json:"progress,omitempty"`
}

func (a *API) listLibraries(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT l.id, l.kind, l.path,
		(SELECT COUNT(*) FROM items i WHERE i.library_id = l.id AND i.kind IN ('movie', 'series'))
		FROM libraries l ORDER BY l.id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	prog := map[int64]float64{}
	if a.cfg.Scanner != nil {
		prog = a.cfg.Scanner.Progress()
	}
	out := []libraryJSON{}
	for rows.Next() {
		var l libraryJSON
		if err := rows.Scan(&l.ID, &l.Kind, &l.Path, &l.ItemCount); err != nil {
			a.internal(w, err)
			return
		}
		if p, ok := prog[l.ID]; ok {
			l.Progress = &p
		}
		a.mu.Lock()
		l.Scanning = a.scanning[l.ID]
		a.mu.Unlock()
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// within reports whether child equals parent or lies inside it.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// pathError is a rejected library path: an error code and an English message.
type pathError struct{ code, msg string }

// checkLibraryPath checks a library folder: absolute, an existing folder
// inside MediaDir (also after following symlinks) and not inside or around
// another library (then a file would be scanned twice). An internal error
// is returned as err; a rejected path as *pathError.
func (a *API) checkLibraryPath(ctx context.Context, raw string, exceptID int64) (string, *pathError, error) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if raw == "" || !filepath.IsAbs(p) {
		return "", &pathError{apierr.CodePathNotAbsolute, "give an absolute path, for example /media/movies"}, nil
	}
	media := filepath.Clean(a.cfg.MediaDir)
	if a.cfg.MediaDir == "" || !within(media, p) || !within(resolve(media), resolve(p)) {
		return "", &pathError{apierr.CodePathOutsideMedia, fmt.Sprintf("the folder must be inside %s", media)}, nil
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() {
		return "", &pathError{apierr.CodePathNotFolder, "this folder does not exist (or is not a folder)"}, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id, path FROM libraries WHERE id != ?`, exceptID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var other string
		if err := rows.Scan(&id, &other); err != nil {
			return "", nil, err
		}
		o := filepath.Clean(other)
		if within(o, p) || within(p, o) || within(resolve(o), resolve(p)) || within(resolve(p), resolve(o)) {
			return "", &pathError{apierr.CodePathOverlaps, fmt.Sprintf("this folder overlaps with library %s", other)}, nil
		}
	}
	return p, nil, rows.Err()
}

// libraryPath runs checkLibraryPath and writes the error response; ok is
// false if a response was written.
func (a *API) libraryPath(w http.ResponseWriter, ctx context.Context, raw string, exceptID int64) (string, bool) {
	p, perr, err := a.checkLibraryPath(ctx, raw, exceptID)
	switch {
	case err != nil:
		a.internal(w, err)
		return "", false
	case perr != nil:
		writeError(w, http.StatusBadRequest, perr.code, perr.msg)
		return "", false
	}
	return p, true
}

type libraryBody struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

func (a *API) createLibrary(w http.ResponseWriter, r *http.Request) {
	var b libraryBody
	if !decode(w, r, &b) {
		return
	}
	if b.Kind != "movies" && b.Kind != "series" {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidLibraryKind, `kind must be "movies" or "series"`)
		return
	}
	p, ok := a.libraryPath(w, r.Context(), b.Path, 0)
	if !ok {
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO libraries(kind, path) VALUES(?, ?)`, b.Kind, p)
	if err != nil {
		writeError(w, http.StatusConflict, apierr.CodeLibraryExists, "this folder already is a library")
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, libraryJSON{ID: id, Kind: b.Kind, Path: p})
}

func (a *API) updateLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var cur libraryJSON
	err := a.db.QueryRowContext(r.Context(), `SELECT id, kind, path FROM libraries WHERE id = ?`, id).Scan(&cur.ID, &cur.Kind, &cur.Path)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	var b libraryBody
	if !decode(w, r, &b) {
		return
	}
	if b.Kind != "" {
		if b.Kind != "movies" && b.Kind != "series" {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidLibraryKind, `kind must be "movies" or "series"`)
			return
		}
		cur.Kind = b.Kind
	}
	if b.Path != "" {
		p, ok := a.libraryPath(w, r.Context(), b.Path, id)
		if !ok {
			return
		}
		cur.Path = p
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE libraries SET kind = ?, path = ? WHERE id = ?`, cur.Kind, cur.Path, id); err != nil {
		writeError(w, http.StatusConflict, apierr.CodeLibraryExists, "this folder already is a library")
		return
	}
	writeJSON(w, http.StatusOK, cur)
}

func (a *API) deleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	a.mu.Lock()
	busy := a.scanning[id]
	a.mu.Unlock()
	if busy {
		writeError(w, http.StatusConflict, apierr.CodeLibraryScanning, "this library is being scanned right now, try again later")
		return
	}
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM libraries WHERE id = ?`, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ratingBackfillLimit is how many age ratings are looked up after each
// enrichment run.
const ratingBackfillLimit = 50

// scanLibrary starts a scan in the background, followed by TMDB enrichment.
func (a *API) scanLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var exists bool
	if err := a.db.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM libraries WHERE id = ?)`, id).Scan(&exists); err != nil {
		a.internal(w, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
		return
	}
	if a.cfg.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeScanUnavailable, "scanning is not available")
		return
	}
	a.mu.Lock()
	if a.scanning[id] {
		a.mu.Unlock()
		writeError(w, http.StatusConflict, apierr.CodeLibraryScanning, "this library is already being scanned")
		return
	}
	a.scanning[id] = true
	a.mu.Unlock()
	a.background(func(ctx context.Context) {
		defer func() {
			a.mu.Lock()
			delete(a.scanning, id)
			a.mu.Unlock()
		}()
		res, err := a.cfg.Scanner.ScanLibrary(ctx, id)
		if err != nil {
			a.log.Warn("scan failed", "library", id, "err", err)
			return
		}
		a.log.Info("scan done", "library", id, "added", res.Added, "updated", res.Updated,
			"removed", res.Removed, "problems", res.Problems)
		if a.cfg.Matcher != nil {
			if _, err := a.cfg.Matcher.EnrichPending(ctx, false); err != nil {
				a.log.Warn("TMDB enrichment failed", "err", err)
				return
			}
			if _, err := a.cfg.Matcher.BackfillRatings(ctx, ratingBackfillLimit); err != nil {
				a.log.Warn("looking up age ratings failed", "err", err)
			}
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

// adminItemJSON is a movie or series as the admin API shows it.
type adminItemJSON struct {
	ID           int64   `json:"id"`
	Kind         string  `json:"kind"`
	Title        string  `json:"title"`
	Year         int     `json:"year,omitempty"`
	LibraryID    int64   `json:"libraryId"`
	Path         string  `json:"path"` // first file of a movie, folder of a series
	TMDBID       *int64  `json:"tmdbId"`
	Rating       *int    `json:"rating"`       // effective Kijkwijzer age: the manual rating, else TMDB's
	RatingSource *string `json:"ratingSource"` // "manual", "tmdb" or null
	Status       string  `json:"status"`
}

// adminItemSelect selects the columns scanAdminItem reads, from items i
// joined with its library l.
const adminItemSelect = `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), i.library_id, i.tmdb_id,
	i.rating, i.rating_override, i.status, l.path,
	COALESCE(CASE i.kind
		WHEN 'movie' THEN (SELECT f.path FROM files f WHERE f.item_id = i.id ORDER BY f.id LIMIT 1)
		WHEN 'series' THEN (SELECT f.path FROM files f JOIN items ep ON ep.id = f.item_id
			JOIN items z ON z.id = ep.parent_id WHERE z.parent_id = i.id ORDER BY f.id LIMIT 1)
	END, '')
	FROM items i JOIN libraries l ON l.id = i.library_id`

func scanAdminItem(rows interface{ Scan(...any) error }) (adminItemJSON, error) {
	var it adminItemJSON
	var tmdbID, rating, override sql.NullInt64
	var libPath, file string
	if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &it.Year, &it.LibraryID, &tmdbID,
		&rating, &override, &it.Status, &libPath, &file); err != nil {
		return it, err
	}
	if tmdbID.Valid {
		it.TMDBID = &tmdbID.Int64
	}
	src := ""
	switch {
	case override.Valid:
		v := int(override.Int64)
		it.Rating, src = &v, "manual"
	case rating.Valid:
		v := int(rating.Int64)
		it.Rating, src = &v, "tmdb"
	}
	if src != "" {
		it.RatingSource = &src
	}
	it.Path = file
	if it.Kind == "series" {
		it.Path = seriesFolder(libPath, file)
	}
	return it, nil
}

// seriesFolder derives the folder of a series from the library path and
// one of its episode files: the first folder below the library ("" without
// files; the library itself for files directly in it).
func seriesFolder(libPath, file string) string {
	if file == "" {
		return ""
	}
	rel, err := filepath.Rel(libPath, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Dir(file)
	}
	if i := strings.IndexByte(rel, filepath.Separator); i > 0 {
		return filepath.Join(libPath, rel[:i])
	}
	return libPath
}

func (a *API) queryAdminItems(ctx context.Context, where string, args ...any) ([]adminItemJSON, error) {
	rows, err := a.db.QueryContext(ctx, adminItemSelect+" "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []adminItemJSON{}
	for rows.Next() {
		it, err := scanAdminItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (a *API) listUnmatched(w http.ResponseWriter, r *http.Request) {
	out, err := a.queryAdminItems(r.Context(),
		`WHERE i.status = 'unrecognized' AND i.kind IN ('movie', 'series') ORDER BY i.sort_title, i.id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	defaultAdminLimit = 50
	maxAdminLimit     = 200
)

// listAdminItems: GET /admin/api/v1/items?unrated=true&offset=&limit= lists
// movies and series without an (effective) age rating, by title. unrated
// is the only filter so far and is required.
func (a *API) listAdminItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("unrated") != "true" {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "give unrated=true")
		return
	}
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
	if lim == 0 {
		lim = defaultAdminLimit
	}
	lim = min(lim, maxAdminLimit)
	const where = `WHERE i.kind IN ('movie', 'series') AND i.rating_override IS NULL AND i.rating IS NULL`
	var total int
	if err := a.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM items i `+where).Scan(&total); err != nil {
		a.internal(w, err)
		return
	}
	items, err := a.queryAdminItems(r.Context(), where+` ORDER BY i.sort_title, i.id LIMIT ? OFFSET ?`, lim, off)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// adminItem looks up movie or series id and writes a 404 if there is no
// such movie or series; ok is false then.
func (a *API) adminItem(w http.ResponseWriter, ctx context.Context, id int64) (adminItemJSON, bool) {
	it, err := scanAdminItem(a.db.QueryRowContext(ctx, adminItemSelect+` WHERE i.id = ? AND i.kind IN ('movie', 'series')`, id))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "movie or series not found")
		return it, false
	}
	if err != nil {
		a.internal(w, err)
		return it, false
	}
	return it, true
}

// getAdminItem: GET /admin/api/v1/items/{id} shows a movie or series.
func (a *API) getAdminItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if it, ok := a.adminItem(w, r.Context(), id); ok {
		writeJSON(w, http.StatusOK, it)
	}
}

// kijkwijzerAges are the valid item ratings (0 = AL).
var kijkwijzerAges = []int{0, 6, 9, 12, 14, 16, 18}

// setItemRating: PUT /admin/api/v1/items/{id}/rating {rating} sets the
// manual age rating of a movie or series (null: clear it, so TMDB's
// applies again). Seasons and episodes inherit the rating of their series.
func (a *API) setItemRating(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		Rating json.RawMessage `json:"rating"`
	}
	if !decode(w, r, &b) {
		return
	}
	var kind string
	err := a.db.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "movie or series not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if kind != "movie" && kind != "series" {
		writeError(w, http.StatusBadRequest, apierr.CodeNotRateable,
			"only movies and series have a rating; seasons and episodes use the rating of their series")
		return
	}
	rating, ok := parseAge(b.Rating, kijkwijzerAges)
	if !ok || b.Rating == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidRating, "rating must be 0, 6, 9, 12, 14, 16, 18 or null")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE items SET rating_override = ? WHERE id = ?`, rating, id); err != nil {
		a.internal(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context())
	if it, ok := a.adminItem(w, r.Context(), id); ok {
		writeJSON(w, http.StatusOK, it)
	}
}

// parseAge reads an age from raw JSON: null (or absent) gives nil, a
// number from allowed gives that number; ok is false for anything else.
func parseAge(raw json.RawMessage, allowed []int) (*int, bool) {
	if raw == nil || string(raw) == "null" {
		return nil, true
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil || !slices.Contains(allowed, n) {
		return nil, false
	}
	return &n, true
}

// assignItem: POST /admin/api/v1/items/{id}/assign {tmdbId} manually
// matches a movie or series.
func (a *API) assignItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		TMDBID int64 `json:"tmdbId"`
	}
	if !decode(w, r, &b) {
		return
	}
	if b.TMDBID <= 0 {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidTMDBID, "give a valid TMDB id")
		return
	}
	var kind string
	err := a.db.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "movie" && kind != "series") {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "movie or series not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if a.cfg.Matcher == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTMDBUnavailable, "TMDB is not available")
		return
	}
	err = a.cfg.Matcher.Assign(r.Context(), id, b.TMDBID)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case tmdb.IsNotFound(err):
		writeError(w, http.StatusNotFound, apierr.CodeTMDBIDNotFound, "this id does not exist at TMDB")
	case errors.Is(err, tmdb.ErrNoKey):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTMDBNoKey, err.Error())
	default:
		a.log.Warn("manual match failed", "item", id, "err", err)
		writeError(w, http.StatusBadGateway, apierr.CodeTMDBFailed, "matching failed; TMDB may be unreachable")
	}
}
