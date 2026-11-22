package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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
			}
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

type unmatchedJSON struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Year      int    `json:"year,omitempty"`
	LibraryID int64  `json:"libraryId"`
	Path      string `json:"path"`
}

func (a *API) listUnmatched(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), i.library_id,
		COALESCE((SELECT f.path FROM files f WHERE f.item_id = i.id ORDER BY f.id LIMIT 1), '')
		FROM items i WHERE i.status = 'unrecognized' AND i.kind IN ('movie', 'series') ORDER BY i.sort_title, i.id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []unmatchedJSON{}
	for rows.Next() {
		var u unmatchedJSON
		if err := rows.Scan(&u.ID, &u.Kind, &u.Title, &u.Year, &u.LibraryID, &u.Path); err != nil {
			a.internal(w, err)
			return
		}
		out = append(out, u)
	}
	writeJSON(w, http.StatusOK, out)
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
