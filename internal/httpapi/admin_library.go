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

	"github.com/flowan/yomi-server/internal/tmdb"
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
		(SELECT COUNT(*) FROM items i WHERE i.library_id = l.id AND i.kind IN ('film', 'serie'))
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

// within meldt of child gelijk is aan parent of erbinnen ligt.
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

// checkLibraryPath controleert een bibliotheekmap: absoluut, een bestaande
// map binnen MediaDir (ook na het volgen van symlinks) en niet in of rond
// een andere bibliotheek (dan zou een bestand twee keer gescand worden).
func (a *API) checkLibraryPath(ctx context.Context, raw string, exceptID int64) (string, string) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if raw == "" || !filepath.IsAbs(p) {
		return "", "geef een absoluut pad op, bijvoorbeeld /media/films"
	}
	media := filepath.Clean(a.cfg.MediaDir)
	if a.cfg.MediaDir == "" || !within(media, p) || !within(resolve(media), resolve(p)) {
		return "", fmt.Sprintf("de map moet binnen %s liggen", media)
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() {
		return "", "deze map bestaat niet (of is geen map)"
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id, path FROM libraries WHERE id != ?`, exceptID)
	if err != nil {
		return "", "interne fout"
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var other string
		if err := rows.Scan(&id, &other); err != nil {
			return "", "interne fout"
		}
		o := filepath.Clean(other)
		if within(o, p) || within(p, o) || within(resolve(o), resolve(p)) || within(resolve(p), resolve(o)) {
			return "", fmt.Sprintf("deze map overlapt met bibliotheek %s", other)
		}
	}
	return p, ""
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
	if b.Kind != "films" && b.Kind != "series" {
		writeError(w, http.StatusBadRequest, `soort moet "films" of "series" zijn`)
		return
	}
	p, msg := a.checkLibraryPath(r.Context(), b.Path, 0)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO libraries(kind, path) VALUES(?, ?)`, b.Kind, p)
	if err != nil {
		writeError(w, http.StatusConflict, "deze map is al een bibliotheek")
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
		writeError(w, http.StatusNotFound, "bibliotheek niet gevonden")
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
		if b.Kind != "films" && b.Kind != "series" {
			writeError(w, http.StatusBadRequest, `soort moet "films" of "series" zijn`)
			return
		}
		cur.Kind = b.Kind
	}
	if b.Path != "" {
		p, msg := a.checkLibraryPath(r.Context(), b.Path, id)
		if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		cur.Path = p
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE libraries SET kind = ?, path = ? WHERE id = ?`, cur.Kind, cur.Path, id); err != nil {
		writeError(w, http.StatusConflict, "deze map is al een bibliotheek")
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
		writeError(w, http.StatusConflict, "deze bibliotheek wordt nu gescand, probeer het straks opnieuw")
		return
	}
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM libraries WHERE id = ?`, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "bibliotheek niet gevonden")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// scanLibrary start op de achtergrond een scan, gevolgd door TMDB-verrijking.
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
		writeError(w, http.StatusNotFound, "bibliotheek niet gevonden")
		return
	}
	if a.cfg.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scannen is niet beschikbaar")
		return
	}
	a.mu.Lock()
	if a.scanning[id] {
		a.mu.Unlock()
		writeError(w, http.StatusConflict, "deze bibliotheek wordt al gescand")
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
			a.log.Warn("scan mislukt", "bibliotheek", id, "err", err)
			return
		}
		a.log.Info("scan klaar", "bibliotheek", id, "nieuw", res.Added, "bijgewerkt", res.Updated,
			"verwijderd", res.Removed, "problemen", res.Problems)
		if a.cfg.Matcher != nil {
			if _, err := a.cfg.Matcher.EnrichPending(ctx, false); err != nil {
				a.log.Warn("TMDB-verrijking mislukt", "err", err)
			}
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "scan gestart"})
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
		FROM items i WHERE i.status = 'niet_herkend' AND i.kind IN ('film', 'serie') ORDER BY i.sort_title, i.id`)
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

// assignItem: POST /admin/api/v1/items/{id}/assign {tmdbId} koppelt een
// film of serie handmatig.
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
		writeError(w, http.StatusBadRequest, "geef een geldig TMDB-nummer op")
		return
	}
	var kind string
	err := a.db.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "film" && kind != "serie") {
		writeError(w, http.StatusNotFound, "film of serie niet gevonden")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if a.cfg.Matcher == nil {
		writeError(w, http.StatusServiceUnavailable, "TMDB is niet beschikbaar")
		return
	}
	err = a.cfg.Matcher.Assign(r.Context(), id, b.TMDBID)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case tmdb.IsNotFound(err):
		writeError(w, http.StatusNotFound, "dit nummer bestaat niet bij TMDB")
	case errors.Is(err, tmdb.ErrNoKey):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		a.log.Warn("handmatig koppelen mislukt", "item", id, "err", err)
		writeError(w, http.StatusBadGateway, "koppelen mislukt; TMDB is mogelijk niet bereikbaar")
	}
}
