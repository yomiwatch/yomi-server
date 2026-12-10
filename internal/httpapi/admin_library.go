package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/library"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

type libraryJSON struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Path      string   `json:"path"`
	ItemCount int      `json:"itemCount"`
	Scanning  bool     `json:"scanning"`
	Progress  *float64 `json:"progress"` // 0..1 while the files are walked and probed, else null
	// LastScanAt and LastScanResult describe the last finished scan (null
	// before the first one).
	LastScanAt     *time.Time      `json:"lastScanAt"`
	LastScanResult json.RawMessage `json:"lastScanResult"`
}

func (a *API) listLibraries(w http.ResponseWriter, r *http.Request) {
	rows, err := a.rd.QueryContext(r.Context(), `SELECT l.id, l.kind, l.path,
		(SELECT COUNT(*) FROM items i WHERE i.library_id = l.id AND i.kind IN ('movie', 'series')),
		l.last_scan_at, l.last_scan_result
		FROM libraries l ORDER BY l.id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	prog := map[int64]scan.Progress{}
	if a.cfg.Scanner != nil {
		prog = a.cfg.Scanner.Progress()
	}
	out := []libraryJSON{}
	for rows.Next() {
		var l libraryJSON
		var at sql.NullInt64
		var result string
		if err := rows.Scan(&l.ID, &l.Kind, &l.Path, &l.ItemCount, &at, &result); err != nil {
			a.internal(w, err)
			return
		}
		if p, ok := prog[l.ID]; ok && (p.Phase == scan.PhaseWalking || p.Phase == scan.PhaseProbing) {
			f := 0.0
			if p.Phase == scan.PhaseProbing && p.Total > 0 {
				f = float64(p.Done) / float64(p.Total)
			}
			l.Progress = &f
		}
		if at.Valid {
			t := time.Unix(at.Int64, 0).UTC()
			l.LastScanAt = &t
		}
		if result != "" && json.Valid([]byte(result)) {
			l.LastScanResult = json.RawMessage(result)
		} else {
			l.LastScanResult = json.RawMessage("null")
		}
		l.Scanning = a.isScanning(l.ID)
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
	rows, err := a.rd.QueryContext(ctx, `SELECT id, path FROM libraries WHERE id != ?`, exceptID)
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
	// HouseholdIDs (create only): the households that get the library;
	// absent: every household.
	HouseholdIDs *[]int64 `json:"householdIds"`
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
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO libraries(kind, path) VALUES(?, ?)`, b.Kind, p)
	if err != nil {
		writeError(w, http.StatusConflict, apierr.CodeLibraryExists, "this folder already is a library")
		return
	}
	id, _ := res.LastInsertId()
	if b.HouseholdIDs == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO household_libraries(household_id, library_id) SELECT id, ? FROM households`, id)
	}
	if err == nil && b.HouseholdIDs != nil {
		for _, h := range *b.HouseholdIDs {
			var exists bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM households WHERE id = ?)`, h).Scan(&exists); err != nil {
				break
			}
			if !exists {
				writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
				return
			}
			if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO household_libraries(household_id, library_id) VALUES(?, ?)`, h, id); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, libraryJSON{ID: id, Kind: b.Kind, Path: p})
}

func (a *API) updateLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var cur libraryJSON
	err := a.rd.QueryRowContext(r.Context(), `SELECT id, kind, path FROM libraries WHERE id = ?`, id).Scan(&cur.ID, &cur.Kind, &cur.Path)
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
	if a.isScanning(id) {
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
	a.counts.invalidate() // its titles are gone
	a.stopDisallowedPlays(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// Codes in lastScanResult.error.
const (
	scanResultStopped = "scan_stopped" // stopped via POST .../scan/stop
	scanResultFailed  = "scan_failed"  // any other error; details only in the log
)

// ErrScanRunning is returned by API.ScanLibrary when the library is
// already being scanned.
var ErrScanRunning = errors.New("this library is already being scanned")

// errScanStopped is the cancel cause of a scan stopped via the admin API.
var errScanStopped = errors.New("scan stopped")

// claimScan registers a scan of library id with a context derived from
// parent that stopScan can cancel. release must be called when the scan
// (and what follows it) is done. ok is false when the library is already
// being scanned.
func (a *API) claimScan(parent context.Context, id int64) (ctx context.Context, release func(), ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, busy := a.scans[id]; busy {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancelCause(parent)
	a.scans[id] = cancel
	return ctx, func() {
		a.mu.Lock()
		delete(a.scans, id)
		delete(a.matching, id)
		a.mu.Unlock()
		a.counts.invalidate() // and after the TMDB matching that follows a scan
		cancel(nil)
	}, true
}

// setMatching marks the claimed scan of library id as being in its TMDB
// matching phase.
func (a *API) setMatching(id int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.scans[id]; ok {
		a.matching[id] = true
	}
}

// Scan phases in GET /status beyond the scanner's own (scan.Phase*).
const scanPhaseMatching = "matching" // TMDB enrichment after the scan

// scanStates lists every started scan (claimed, or known to the scanner)
// with its phase, by library id.
func (a *API) scanStates() []statusScanJSON {
	prog := map[int64]scan.Progress{}
	if a.cfg.Scanner != nil {
		prog = a.cfg.Scanner.Progress()
	}
	a.mu.Lock()
	ids := make([]int64, 0, len(a.scans)+len(prog))
	matching := map[int64]bool{}
	for id := range a.scans {
		ids = append(ids, id)
		matching[id] = a.matching[id]
	}
	a.mu.Unlock()
	for id := range prog {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := make([]statusScanJSON, 0, len(ids))
	for _, id := range ids {
		st := statusScanJSON{LibraryID: id, Phase: scan.PhaseQueued}
		p, ok := prog[id]
		switch {
		case matching[id]:
			st.Phase = scanPhaseMatching
			if a.cfg.Matcher != nil {
				if done, total, running := a.cfg.Matcher.Progress(); running {
					st.Done, st.Total = done, &total
				}
			}
		case ok && p.Phase == scan.PhaseProbing:
			total := p.Total
			st.Phase, st.Done, st.Total = p.Phase, p.Done, &total
		case ok:
			st.Phase, st.Done = p.Phase, p.Done
		}
		out = append(out, st)
	}
	return out
}

func (a *API) isScanning(id int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.scans[id]
	return ok
}

// runScan scans library id with the claimed ctx and stores the outcome as
// the library's last scan.
func (a *API) runScan(ctx context.Context, id int64) (scan.Result, error) {
	res, err := a.cfg.Scanner.ScanLibrary(ctx, id)
	// GET /status counts what the scan added or removed from its next poll
	// on, not only once the counts cache expires.
	a.counts.invalidate()
	if rerr := recordScan(context.WithoutCancel(ctx), a.db, id, res, err, context.Cause(ctx), a.now()); rerr != nil {
		a.log.Warn("storing the last scan failed", "library", id, "err", rerr)
	}
	return res, err
}

// recordScan stores the outcome of a scan in libraries.last_scan_at and
// last_scan_result: {added, updated, removed, problems}, or {error: code}
// with scan_stopped when the scan was stopped via the admin API (cause is
// errScanStopped) and scan_failed for any other error (never the error
// text, which may name paths; that is logged). cause is the cancel cause
// of the scan's context (nil while it is not done): a scan cut off because
// the server stops is not recorded at all, so the previous one stays.
func recordScan(ctx context.Context, db *sql.DB, libraryID int64, res scan.Result, err, cause error, at time.Time) error {
	var v any = map[string]int{"added": res.Added, "updated": res.Updated, "removed": res.Removed, "problems": res.Problems}
	switch {
	case err == nil:
	case errors.Is(cause, errScanStopped):
		v = map[string]string{"error": scanResultStopped}
	case cause != nil:
		return nil // the server is stopping
	default:
		v = map[string]string{"error": scanResultFailed}
	}
	b, jerr := json.Marshal(v)
	if jerr != nil {
		return jerr
	}
	_, err = db.ExecContext(ctx, `UPDATE libraries SET last_scan_at = ?, last_scan_result = ? WHERE id = ?`,
		at.Unix(), string(b), libraryID)
	return err
}

// ScanLibrary scans one library for the scan loop: registered like an
// admin scan, so the admin API shows it as scanning and can stop it, and
// with its outcome stored as the library's last scan. It returns
// ErrScanRunning (and does nothing) when the library is already being
// scanned. TMDB enrichment is left to the caller.
func (a *API) ScanLibrary(ctx context.Context, libraryID int64) (scan.Result, error) {
	if a.cfg.Scanner == nil {
		return scan.Result{}, errors.New("scanning is not available")
	}
	sctx, release, ok := a.claimScan(ctx, libraryID)
	if !ok {
		return scan.Result{}, ErrScanRunning
	}
	defer release()
	return a.runScan(sctx, libraryID)
}

// scanLibrary starts a scan in the background, followed by TMDB enrichment.
func (a *API) scanLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if !a.libraryExists(w, r.Context(), id) {
		return
	}
	if a.cfg.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeScanUnavailable, "scanning is not available")
		return
	}
	ctx, release, ok := a.claimScan(a.bgContext(), id)
	if !ok {
		writeError(w, http.StatusConflict, apierr.CodeLibraryScanning, "this library is already being scanned")
		return
	}
	a.background(func(context.Context) {
		defer release()
		start := a.now()
		res, err := a.runScan(ctx, id)
		if err == nil && a.cfg.Matcher != nil {
			a.setMatching(id) // before recording, so the scan never shows as queued in between
		}
		follow, evErr := a.events.RecordScan(ctx, id, start, res, err)
		if evErr != nil {
			a.log.Warn("writing scan events failed", "library", id, "err", evErr)
		}
		if err != nil {
			switch cause := context.Cause(ctx); {
			case errors.Is(cause, errScanStopped):
				a.log.Info("scan stopped", "library", id)
			case cause != nil: // the server is stopping
			default:
				a.log.Warn("scan failed", "library", id, "err", err)
			}
			return
		}
		a.log.Info("scan done", "library", id, "added", res.Added, "updated", res.Updated,
			"removed", res.Removed, "problems", res.Problems)
		a.enrichAfterScan(ctx)
		// After the enrichment, so titles TMDB could not match count too.
		if ctx.Err() == nil {
			if err := a.events.RecordUnrecognized(ctx, follow); err != nil {
				a.log.Warn("writing unrecognized events failed", "library", id, "err", err)
			}
		}
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

// stopScan: POST /libraries/{id}/scan/stop stops the running scan of a
// library. After the folder walk of an admin scan it only stops the TMDB
// matching (the scan's result stays). A scan still waiting for another
// library's scan stops as soon as it gets its turn.
func (a *API) stopScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if !a.libraryExists(w, r.Context(), id) {
		return
	}
	a.mu.Lock()
	cancel, running := a.scans[id]
	a.mu.Unlock()
	if !running {
		writeError(w, http.StatusConflict, apierr.CodeScanNotRunning, "this library is not being scanned")
		return
	}
	cancel(errScanStopped)
	w.WriteHeader(http.StatusNoContent)
}

// scanItem: POST /admin/api/v1/items/{id}/scan scans the folders of one
// movie or series and answers what it did: {added, updated, removed,
// problems, gone}, gone when the title has no files left and was removed.
// New items are matched with TMDB afterwards, in the background.
func (a *API) scanItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var lib int64
	var kind string
	err := a.rd.QueryRowContext(r.Context(), `SELECT library_id, kind FROM items WHERE id = ?`, id).Scan(&lib, &kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "movie" && kind != "series") {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "movie or series not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if a.cfg.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeScanUnavailable, "scanning is not available")
		return
	}
	if a.isScanning(lib) {
		writeError(w, http.StatusConflict, apierr.CodeLibraryScanning, "this library is already being scanned")
		return
	}
	res, err := a.cfg.Scanner.ScanTitle(r.Context(), id)
	a.counts.invalidate()
	switch {
	case errors.Is(err, scan.ErrBusy):
		writeError(w, http.StatusConflict, apierr.CodeScanBusy, "another scan is running")
		return
	case errors.Is(err, scan.ErrNotTitle):
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "movie or series not found")
		return
	case err != nil:
		a.log.Warn("title scan failed", "item", id, "err", err)
		writeError(w, http.StatusInternalServerError, apierr.CodeTitleScanFailed, "the title could not be scanned")
		return
	}
	var exists bool
	if err := a.rd.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM items WHERE id = ?)`, id).Scan(&exists); err != nil {
		a.internal(w, err)
		return
	}
	a.log.Info("title scan done", "item", id, "added", res.Added, "updated", res.Updated,
		"removed", res.Removed, "problems", res.Problems)
	if res.Added > 0 {
		a.background(a.enrichAfterScan)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"added": res.Added, "updated": res.Updated, "removed": res.Removed, "problems": res.Problems, "gone": !exists,
	})
}

// setEpisodeNumber: PUT /admin/api/v1/episodes/{id}/number {season,
// episode} sets an episode's number by hand (it survives rescans) and
// moves its files there now; it answers {seriesId, episodeId}, the items
// that hold the files afterwards.
func (a *API) setEpisodeNumber(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		Season  *float64 `json:"season"`
		Episode *float64 `json:"episode"`
	}
	if !decode(w, r, &b) {
		return
	}
	valid := func(n *float64, lowest float64) bool {
		return n != nil && *n == math.Trunc(*n) && *n >= lowest && *n <= scan.MaxEpisodeNumber
	}
	if !valid(b.Season, 0) || !valid(b.Episode, 1) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidEpisodeNumber,
			fmt.Sprintf("give a season from 0 and an episode from 1, both at most %d", scan.MaxEpisodeNumber))
		return
	}
	season, episode := int(*b.Season), int(*b.Episode)
	a.renumberEpisode(w, r, id, func(ctx context.Context) (int64, int64, error) {
		return a.cfg.Scanner.SetEpisodeNumber(ctx, id, season, episode)
	})
}

// clearEpisodeNumber: DELETE /admin/api/v1/episodes/{id}/number removes
// the number set by hand and places the episode's files by their file
// names again; it answers like setEpisodeNumber.
func (a *API) clearEpisodeNumber(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	a.renumberEpisode(w, r, id, func(ctx context.Context) (int64, int64, error) {
		return a.cfg.Scanner.ClearEpisodeNumber(ctx, id)
	})
}

// renumberEpisode checks episode id and its library, runs fn and writes
// {seriesId, episodeId}. New episodes are matched with TMDB afterwards, in
// the background.
func (a *API) renumberEpisode(w http.ResponseWriter, r *http.Request, id int64, fn func(context.Context) (int64, int64, error)) {
	var lib int64
	var kind string
	err := a.rd.QueryRowContext(r.Context(), `SELECT library_id, kind FROM items WHERE id = ?`, id).Scan(&lib, &kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "episode") {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "episode not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if a.cfg.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeScanUnavailable, "scanning is not available")
		return
	}
	if a.isScanning(lib) {
		writeError(w, http.StatusConflict, apierr.CodeLibraryScanning, "this library is being scanned")
		return
	}
	seriesID, episodeID, err := fn(r.Context())
	switch {
	case errors.Is(err, scan.ErrBusy):
		writeError(w, http.StatusConflict, apierr.CodeScanBusy, "another scan is running")
		return
	case errors.Is(err, scan.ErrNotEpisode):
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "episode not found")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	a.counts.invalidate()
	a.log.Info("episode renumbered", "item", id, "series", seriesID, "episode", episodeID)
	a.background(a.enrichAfterScan)
	writeJSON(w, http.StatusOK, map[string]int64{"seriesId": seriesID, "episodeId": episodeID})
}

// libraryExists writes a 404 (or 500) and returns false when library id
// does not exist.
func (a *API) libraryExists(w http.ResponseWriter, ctx context.Context, id int64) bool {
	var exists bool
	if err := a.rd.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE id = ?)`, id).Scan(&exists); err != nil {
		a.internal(w, err)
		return false
	}
	if !exists {
		writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
		return false
	}
	return true
}

// enrichAfterScan matches new items with TMDB, looks up age ratings and
// then merges movie versions.
func (a *API) enrichAfterScan(ctx context.Context) {
	a.enrich(ctx)
	if ctx.Err() == nil {
		a.MergeVersions(ctx, 0)
	}
}

func (a *API) enrich(ctx context.Context) {
	if a.cfg.Matcher == nil {
		return
	}
	if _, err := a.cfg.Matcher.EnrichPending(ctx, false); err != nil {
		a.log.Warn("TMDB enrichment failed", "err", err)
		return
	}
	if _, err := a.cfg.Matcher.BackfillRatings(ctx, tmdb.BackfillLimit); err != nil {
		a.log.Warn("looking up age ratings failed", "err", err)
	}
	a.ResumeRefetches()
}

// adminItemJSON is a movie or series as the admin API shows it.
type adminItemJSON struct {
	ID           int64   `json:"id"`
	Kind         string  `json:"kind"`
	Title        string  `json:"title"`
	Year         *int    `json:"year"` // null when unknown
	LibraryID    int64   `json:"libraryId"`
	Path         string  `json:"path"` // first file of a movie, folder of a series
	TMDBID       *int64  `json:"tmdbId"`
	Rating       *int    `json:"rating"`       // effective age: the manual rating, else TMDB's
	RatingSource *string `json:"ratingSource"` // "manual", "tmdb" or null
	// KidsOverride: whether a movie or series is for children by hand
	// (shown to profiles that see only titles for children); null: by its
	// genres, see KidsByGenre.
	KidsOverride *bool `json:"kidsOverride"`
	// KidsByGenre: it has a genre for children (Animation, Family, Kids).
	KidsByGenre bool   `json:"kidsByGenre"`
	Status      string `json:"status"`

	year          int    // 0 when unknown; for suggestions
	libPath, file string // for suggestions; not shown
}

// adminItemColumns are the columns scanAdminItem reads; adminItemFrom is
// the FROM clause they need (items i joined with its library l).
const adminItemColumns = `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), i.library_id, i.tmdb_id,
	i.rating, i.rating_override, i.kids_override,
	EXISTS (SELECT 1 FROM item_genres kg WHERE kg.item_id = i.id AND kg.genre_id IN (` + catalog.KidsGenreList + `)),
	i.status, l.path,
	COALESCE(CASE i.kind
		WHEN 'movie' THEN (SELECT f.path FROM files f WHERE f.item_id = i.id ORDER BY f.id LIMIT 1)
		WHEN 'series' THEN (SELECT f.path FROM files f JOIN items ep ON ep.id = f.item_id
			JOIN items z ON z.id = ep.parent_id WHERE z.parent_id = i.id ORDER BY f.id LIMIT 1)
	END, '')`

const adminItemFrom = `
	FROM items i JOIN libraries l ON l.id = i.library_id`

// adminItemSelect selects the columns scanAdminItem reads, from items i
// joined with its library l.
const adminItemSelect = adminItemColumns + adminItemFrom

// scanAdminItem reads the adminItemSelect columns; extra receives columns
// that follow them.
func scanAdminItem(rows interface{ Scan(...any) error }, extra ...any) (adminItemJSON, error) {
	var it adminItemJSON
	var tmdbID, rating, override sql.NullInt64
	var kids sql.NullBool
	var libPath, file string
	dest := append([]any{&it.ID, &it.Kind, &it.Title, &it.year, &it.LibraryID, &tmdbID,
		&rating, &override, &kids, &it.KidsByGenre, &it.Status, &libPath, &file}, extra...)
	if err := rows.Scan(dest...); err != nil {
		return it, err
	}
	if it.year > 0 {
		y := it.year
		it.Year = &y
	}
	if tmdbID.Valid {
		it.TMDBID = &tmdbID.Int64
	}
	if kids.Valid {
		it.KidsOverride = &kids.Bool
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
	it.libPath, it.file = libPath, file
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
	rows, err := a.rd.QueryContext(ctx, adminItemSelect+" "+where, args...)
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

// unmatchedJSON is an unmatched item with a pre-filled search for the
// "Match manually" dialog.
type unmatchedJSON struct {
	adminItemJSON
	SuggestedQuery string `json:"suggestedQuery"`
	SuggestedYear  *int   `json:"suggestedYear"`
}

// suggestSearch derives a TMDB search from the file name of a movie or from
// the series folder (the first folder below the library).
func suggestSearch(it adminItemJSON) (string, *int) {
	var p scan.Parsed
	rel := it.file
	if r, err := filepath.Rel(it.libPath, it.file); it.file != "" && err == nil && within(it.libPath, it.file) {
		rel = r
	} else {
		rel = filepath.Base(it.file)
	}
	rel = filepath.ToSlash(rel)
	switch {
	case it.file == "":
		p = scan.Parsed{Title: it.Title, Year: it.year}
	case it.Kind == "series":
		if i := strings.IndexByte(rel, '/'); i > 0 {
			// ".mkv" keeps ParseMoviePath from cutting a year off as an extension.
			p = scan.ParseMoviePath(rel[:i] + ".mkv")
		} else {
			p = scan.ParseEpisodePath(rel)
		}
	default:
		p = scan.ParseMoviePath(rel)
	}
	if p.Title == "" {
		p.Title = it.Title
	}
	var year *int
	if p.Year > 0 {
		year = &p.Year
	}
	return p.Title, year
}

func (a *API) listUnmatched(w http.ResponseWriter, r *http.Request) {
	items, err := a.queryAdminItems(r.Context(),
		`WHERE i.status = 'unrecognized' AND i.tmdb_id IS NULL AND i.kind IN ('movie', 'series') ORDER BY i.sort_title, i.id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]unmatchedJSON, 0, len(items))
	for _, it := range items {
		q, y := suggestSearch(it)
		out = append(out, unmatchedJSON{adminItemJSON: it, SuggestedQuery: q, SuggestedYear: y})
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	maxSearchResults = 20
	maxSearchQuery   = 200
	searchPosterSize = "w185"
)

type searchResultJSON struct {
	TMDBID    int64          `json:"tmdbId"`
	Title     string         `json:"title"`
	Year      *int           `json:"year"`
	Overview  string         `json:"overview"`
	PosterURL *string        `json:"posterUrl"`
	InLibrary *inLibraryJSON `json:"inLibrary,omitempty"`
}

// inLibraryJSON is the movie of the library that already has a search
// result as its match: matching the item with it makes the item a version
// of that movie.
type inLibraryJSON struct {
	ItemID int64  `json:"itemId"`
	Title  string `json:"title"`
	Year   *int   `json:"year"`
}

// searchTMDB: GET /admin/api/v1/tmdb/search?kind=movie|series&q=&year=&item=
// searches TMDB by title for the "Match manually" dialog. With item (the
// movie being matched) a movie result that another movie of its library
// already has as its match carries inLibrary.
func (a *API) searchTMDB(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	title := strings.TrimSpace(q.Get("q"))
	if kind != "movie" && kind != "series" {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, `kind must be "movie" or "series"`)
		return
	}
	if n := utf8.RuneCountInString(title); n < 1 || n > maxSearchQuery {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "q must be 1 to 200 characters")
		return
	}
	year := 0
	if s := q.Get("year"); s != "" {
		y, err := strconv.Atoi(s)
		if err != nil || y < 1870 || y > 2100 {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "year must be a number from 1870 to 2100")
			return
		}
		year = y
	}
	var item int64
	if s := q.Get("item"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "item must be the id of a movie")
			return
		}
		item = n
	}
	if a.cfg.Search == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTMDBNoKey, tmdb.ErrNoKey.Error())
		return
	}
	var res []tmdb.Result
	var err error
	if kind == "movie" {
		res, err = a.cfg.Search.SearchMovie(r.Context(), title, year)
	} else {
		res, err = a.cfg.Search.SearchTV(r.Context(), title, year)
	}
	switch {
	case errors.Is(err, tmdb.ErrNoKey):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTMDBNoKey, err.Error())
		return
	case err != nil:
		a.log.Warn("TMDB search failed", "err", err)
		writeError(w, http.StatusBadGateway, apierr.CodeTMDBFailed, "TMDB search failed; TMDB may be unreachable")
		return
	}
	// An exact title (and year) first, by the rules of the automatic match.
	res = tmdb.Rank(res, title, year)
	out := make([]searchResultJSON, 0, min(len(res), maxSearchResults))
	for _, t := range res[:min(len(res), maxSearchResults)] {
		it := searchResultJSON{TMDBID: t.ID, Title: t.Title, Overview: t.Overview}
		if t.Year > 0 {
			y := t.Year
			it.Year = &y
		}
		if t.PosterPath != "" {
			u := a.cfg.Search.ImageURL(searchPosterSize, t.PosterPath)
			it.PosterURL = &u
		}
		out = append(out, it)
	}
	if kind == "movie" && item > 0 {
		if err := a.markInLibrary(r.Context(), item, out); err != nil {
			a.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// markInLibrary sets InLibrary on the results that another movie of item's
// library has as its match (the oldest one: the one a merge keeps).
func (a *API) markInLibrary(ctx context.Context, item int64, out []searchResultJSON) error {
	for i := range out {
		var in inLibraryJSON
		var year sql.NullInt64
		err := a.rd.QueryRowContext(ctx, `SELECT o.id, o.title, o.year FROM items o JOIN items i ON i.id = ?
			WHERE o.library_id = i.library_id AND o.kind = 'movie' AND o.id <> i.id AND o.tmdb_id = ?
			AND o.status <> 'unrecognized' ORDER BY o.id LIMIT 1`, item, out[i].TMDBID).Scan(&in.ItemID, &in.Title, &year)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if year.Valid && year.Int64 > 0 {
			y := int(year.Int64)
			in.Year = &y
		}
		out[i].InLibrary = &in
	}
	return nil
}

const (
	defaultAdminLimit  = 50
	defaultBrowseLimit = 60
	maxAdminLimit      = 200
)

// adminBrowseItemJSON is a movie or series in the media browser list.
type adminBrowseItemJSON struct {
	adminItemJSON
	Poster       string `json:"poster"`       // image URL or ""
	AddedAt      int64  `json:"addedAt"`      // for a series: newest episode
	EpisodeCount int    `json:"episodeCount"` // series only, specials excluded, 0 for movies

	// Of the played file (movies); zero values for a series or a movie
	// without a usable file.
	DurationS         float64            `json:"durationS"`
	Quality           *catalog.VideoInfo `json:"quality"`
	SubtitleLanguages []string           `json:"subtitleLanguages"` // track order, deduplicated, unknown dropped
	SeasonCount       int                `json:"seasonCount"`       // series: seasons (not specials) with episodes; 0 for movies

	// Per wanted language: ok | pending | partial | none. A series folds its
	// episodes; SubtitleCoverage counts them (series only).
	SubtitleStatus   map[string]string               `json:"subtitleStatus"`
	SubtitleCoverage map[string]subtitleCoverageJSON `json:"subtitleCoverage,omitempty"`

	// Pre-filled TMDB search of an unrecognized item (see suggestSearch).
	SuggestedQuery *string `json:"suggestedQuery,omitempty"`
	SuggestedYear  *int    `json:"suggestedYear,omitempty"`
}

// suggestionFor is the pre-filled TMDB search of an unrecognized item; nil, nil otherwise.
func suggestionFor(it adminItemJSON) (*string, *int) {
	if it.Status != "unrecognized" {
		return nil, nil
	}
	q, y := suggestSearch(it)
	return &q, y
}

// browseItems answers GET /admin/api/v1/items?kind=movie|series&q=&sort=
// &library=&offset=&limit= for the media browser: every movie or series,
// recognized or not, without age filtering.
func (a *API) browseItems(w http.ResponseWriter, r *http.Request, off, lim int) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "movie" && kind != "series" {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "kind must be movie or series")
		return
	}
	var order string
	switch q.Get("sort") {
	case "", "recent":
		order = catalog.SortAdded + ` DESC, i.id DESC`
	case "title":
		order = `i.sort_title, i.id`
	case "year":
		order = `i.year IS NULL, i.year DESC, i.sort_title, i.id`
	default:
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "sort must be recent, title or year")
		return
	}
	where := ` WHERE i.kind = ?`
	args := []any{kind}
	if s := q.Get("library"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "library must be a library id")
			return
		}
		where += ` AND i.library_id = ?`
		args = append(args, id)
	}
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
		like := "%" + esc.Replace(strings.ToLower(s)) + "%"
		where += ` AND (lower(i.title) LIKE ? ESCAPE '\' OR i.sort_title LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	// counts ignore the filter; the filter narrows the list only.
	const unratedCond = `i.rating_override IS NULL AND i.rating IS NULL`
	var counts struct {
		KindTotal    int `json:"kindTotal"` // every item of the kind, ignoring q, library and filter
		All          int `json:"all"`
		Unrecognized int `json:"unrecognized"`
		Unrated      int `json:"unrated"`
		NoSubs       int `json:"noSubs"` // the played file lacks the first wanted language
	}
	langs := a.subtitleLanguagesOn(r.Context())
	first := ""
	if len(langs) > 0 {
		first = langs[0]
	}
	noSubsSQL, noSubsArgs := noSubsCond(kind, first)
	if err := a.rd.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM items WHERE kind = ?`, kind).Scan(&counts.KindTotal); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.rd.QueryRowContext(r.Context(), `SELECT COUNT(*),
		COALESCE(SUM(i.status = 'unrecognized'), 0), COALESCE(SUM(`+unratedCond+`), 0), COALESCE(SUM(`+noSubsSQL+`), 0) FROM items i`+where, append(noSubsArgs, args...)...).
		Scan(&counts.All, &counts.Unrecognized, &counts.Unrated, &counts.NoSubs); err != nil {
		a.internal(w, err)
		return
	}
	total := counts.All
	switch q.Get("filter") {
	case "", "all":
	case "unrecognized":
		where += ` AND i.status = 'unrecognized'`
		total = counts.Unrecognized
	case "unrated":
		where += ` AND ` + unratedCond
		total = counts.Unrated
	case "nosubs":
		where += ` AND ` + noSubsSQL
		args = append(args, noSubsArgs...)
		total = counts.NoSubs
	default:
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "filter must be all, unrecognized, unrated or nosubs")
		return
	}
	sel := adminItemColumns + `,
	i.poster, ` + catalog.SortAdded + `,
	CASE WHEN i.kind = 'series' THEN (SELECT COUNT(*) FROM items e JOIN items s ON e.parent_id = s.id
		WHERE s.parent_id = i.id AND s.season > 0 AND e.kind = 'episode') ELSE 0 END,
	CASE WHEN i.kind = 'series' THEN (SELECT COUNT(*) FROM items s WHERE s.parent_id = i.id AND s.kind = 'season' AND s.season > 0
		AND EXISTS (SELECT 1 FROM items e WHERE e.parent_id = s.id AND e.kind = 'episode')) ELSE 0 END` + adminItemFrom
	rows, err := a.rd.QueryContext(r.Context(), sel+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, lim, off)...)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	items := []adminBrowseItemJSON{}
	for rows.Next() {
		var b adminBrowseItemJSON
		var poster string
		it, err := scanAdminItem(rows, &poster, &b.AddedAt, &b.EpisodeCount, &b.SeasonCount)
		if err != nil {
			a.internal(w, err)
			return
		}
		b.adminItemJSON = it
		b.SuggestedQuery, b.SuggestedYear = suggestionFor(it)
		b.SubtitleLanguages = []string{}
		b.SubtitleStatus = map[string]string{}
		if poster != "" {
			b.Poster = a.catalog.ImageURL(poster)
		}
		items = append(items, b)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	rows.Close()
	var movieIDs []int64
	for _, b := range items {
		if b.Kind == "movie" {
			movieIDs = append(movieIDs, b.ID)
		}
	}
	files, err := a.catalog.FilesOf(r.Context(), movieIDs)
	if err != nil {
		a.internal(w, err)
		return
	}
	for i := range items {
		pf, ok := catalog.PickPlayable(files[items[i].ID])
		if !ok || pf.Problem != "" {
			continue
		}
		items[i].DurationS = pf.Info.DurationS
		items[i].Quality = catalog.VideoOf(pf.Info)
		for _, st := range pf.Info.Subtitles {
			l := subs.ISO1(st.Language)
			if l != "" && !st.Image && play.IsTextSubtitle(st.Codec) && !slices.Contains(items[i].SubtitleLanguages, l) {
				items[i].SubtitleLanguages = append(items[i].SubtitleLanguages, l)
			}
		}
	}
	if err := a.pageSubtitles(r.Context(), items, files, langs); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "counts": counts, "subtitleLanguages": langs})
}

// listAdminItems: GET /admin/api/v1/items?unrated=true&offset=&limit= lists
// movies and series without an (effective) age rating, by title. Without
// unrated=true it is the media browser list (see browseItems).
func (a *API) listAdminItems(w http.ResponseWriter, r *http.Request) {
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
	if q.Get("unrated") != "true" {
		if lim == 0 {
			lim = defaultBrowseLimit
		}
		a.browseItems(w, r, off, min(lim, maxAdminLimit))
		return
	}
	if lim == 0 {
		lim = defaultAdminLimit
	}
	lim = min(lim, maxAdminLimit)
	const where = `WHERE i.kind IN ('movie', 'series') AND i.rating_override IS NULL AND i.rating IS NULL`
	var total int
	if err := a.rd.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM items i `+where).Scan(&total); err != nil {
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
	it, err := scanAdminItem(a.rd.QueryRowContext(ctx, adminItemSelect+` WHERE i.id = ? AND i.kind IN ('movie', 'series')`, id))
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

// adminDetailJSON is GET /admin/api/v1/items/{id}: the list fields plus
// the text, artwork and, per kind, the files or the seasons with episodes.
type adminDetailJSON struct {
	adminItemJSON
	Overview    string            `json:"overview"`
	LibraryName string            `json:"libraryName"` // folder name of the library
	AddedAt     int64             `json:"addedAt"`     // series: newest episode
	DurationS   float64           `json:"durationS"`   // movie: the played file; 0 otherwise
	Poster      string            `json:"poster"`
	Backdrop    string            `json:"backdrop"`
	Files       []adminFileJSON   `json:"files,omitempty"`   // movie
	Seasons     []adminSeasonJSON `json:"seasons,omitempty"` // series

	SubtitleLanguages []string          `json:"subtitleLanguages"`        // the wanted languages
	SubtitleStatus    map[string]string `json:"subtitleStatus,omitempty"` // movie: per wanted language of the played file

	SuggestedQuery *string `json:"suggestedQuery,omitempty"` // unrecognized only
	SuggestedYear  *int    `json:"suggestedYear,omitempty"`
}

type adminFileJSON struct {
	ID         int64                   `json:"id"`
	Path       string                  `json:"path"`
	Size       int64                   `json:"size"`
	Playable   bool                    `json:"playable"` // the file catalog.PlayableFile picks
	Problem    string                  `json:"problem"`
	DurationS  float64                 `json:"durationS"`
	VideoCodec string                  `json:"videoCodec"` // e.g. "hevc"; "" when unknown or problem
	Container  string                  `json:"container"`  // e.g. "matroska,webm"
	Video      *catalog.VideoInfo      `json:"video"`
	Audio      []catalog.AudioTrack    `json:"audio"`
	Subtitles  []catalog.SubtitleTrack `json:"subtitles"` // embedded tracks

	SubtitleFiles []adminSubtitleJSON    `json:"subtitleFiles"` // sidecar, downloaded and corrected files
	SubtitleJobs  []adminSubtitleJobJSON `json:"subtitleJobs"`  // last search per wanted language
}

type adminSeasonJSON struct {
	ID       int64              `json:"id"`
	Season   int                `json:"season"` // 0 = specials / unrecognised
	Episodes []adminEpisodeJSON `json:"episodes"`
}

type adminEpisodeJSON struct {
	ID        int64           `json:"id"`
	Episode   *int            `json:"episode"`
	Title     string          `json:"title"`
	Still     string          `json:"still"`
	Status    string          `json:"status"`
	NumberSet bool            `json:"numberSet"` // its number was set by hand (episode_numbers)
	DurationS float64         `json:"durationS"` // the played file; 0 when none
	AddedAt   int64           `json:"addedAt"`
	Files     []adminFileJSON `json:"files"`

	SubtitleStatus map[string]string `json:"subtitleStatus"` // per wanted language: ok | pending | none
}

// adminImageURL is the URL of an image key, "" for no image.
func (a *API) adminImageURL(key string) string {
	if key == "" {
		return ""
	}
	return a.catalog.ImageURL(key)
}

// adminFiles lists the given files of a movie or episode; the one
// catalog.PickPlayable picks is marked playable.
func adminFiles(files []catalog.File) []adminFileJSON {
	var playable int64
	if pf, ok := catalog.PickPlayable(files); ok && pf.Problem == "" {
		playable = pf.ID
	}
	out := make([]adminFileJSON, 0, len(files))
	for _, f := range files {
		j := adminFileJSON{ID: f.ID, Path: f.Path, Size: f.Size, Problem: f.Problem, Playable: f.ID == playable,
			Audio: []catalog.AudioTrack{}, Subtitles: []catalog.SubtitleTrack{}}
		if f.Problem == "" {
			j.DurationS = f.Info.DurationS
			j.VideoCodec, j.Container = f.Info.Video.Codec, f.Info.Container
			j.Video = catalog.VideoOf(f.Info)
			j.Audio, j.Subtitles = catalog.Tracks(f.Info)
			for i, st := range j.Subtitles {
				if l := subs.ISO1(st.Language); l != "" {
					j.Subtitles[i].Language = l
				}
			}
		}
		out = append(out, j)
	}
	return out
}

// playedDuration is the runtime of the file catalog.PickPlayable picks; 0
// without a usable file.
func playedDuration(files []catalog.File) float64 {
	if pf, ok := catalog.PickPlayable(files); ok && pf.Problem == "" {
		return pf.Info.DurationS
	}
	return 0
}

// adminSeasons lists the seasons of a series with their episodes: regular
// seasons ascending, season 0 (specials) last; episodes by number, those
// without a number last.
func (a *API) adminSeasons(ctx context.Context, seriesID int64, langs []string) ([]adminSeasonJSON, error) {
	srows, err := a.rd.QueryContext(ctx, `SELECT id, COALESCE(season, 0) FROM items
		WHERE kind = 'season' AND parent_id = ?
		ORDER BY COALESCE(season, 0) = 0, COALESCE(season, 0), id`, seriesID)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	seasons := []adminSeasonJSON{}
	idx := map[int64]int{}
	for srows.Next() {
		s := adminSeasonJSON{Episodes: []adminEpisodeJSON{}}
		if err := srows.Scan(&s.ID, &s.Season); err != nil {
			return nil, err
		}
		idx[s.ID] = len(seasons)
		seasons = append(seasons, s)
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	erows, err := a.rd.QueryContext(ctx, `SELECT e.parent_id, e.id, e.episode, e.title, e.still, e.status, e.added_at,
			EXISTS (SELECT 1 FROM files f JOIN episode_numbers n ON n.path = f.path WHERE f.item_id = e.id)
		FROM items e JOIN items s ON s.id = e.parent_id
		WHERE e.kind = 'episode' AND s.parent_id = ?
		ORDER BY e.episode IS NULL, e.episode, e.id`, seriesID)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		var parent int64
		var ep adminEpisodeJSON
		var still string
		if err := erows.Scan(&parent, &ep.ID, &ep.Episode, &ep.Title, &still, &ep.Status, &ep.AddedAt, &ep.NumberSet); err != nil {
			return nil, err
		}
		ep.Still = a.adminImageURL(still)
		i, ok := idx[parent]
		if !ok {
			continue
		}
		seasons[i].Episodes = append(seasons[i].Episodes, ep)
	}
	if err := erows.Err(); err != nil {
		return nil, err
	}
	var epIDs []int64
	for i := range seasons {
		for _, ep := range seasons[i].Episodes {
			epIDs = append(epIDs, ep.ID)
		}
	}
	files, err := a.catalog.FilesOf(ctx, epIDs)
	if err != nil {
		return nil, err
	}
	fs, err := a.loadFileSubs(ctx, fileIDsOf(files))
	if err != nil {
		return nil, err
	}
	for i := range seasons {
		for j := range seasons[i].Episodes {
			ep := &seasons[i].Episodes[j]
			ep.Files = adminFiles(files[ep.ID])
			attachSubtitles(ep.Files, fs)
			ep.SubtitleStatus, _ = playedSubtitleStatus(files[ep.ID], fs, langs)
			ep.DurationS = playedDuration(files[ep.ID])
		}
	}
	return seasons, nil
}

// getAdminItem: GET /admin/api/v1/items/{id} shows a movie or series with
// its files (movie) or seasons and episodes (series).
func (a *API) getAdminItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	it, ok := a.adminItem(w, ctx, id)
	if !ok {
		return
	}
	d := adminDetailJSON{adminItemJSON: it}
	d.SuggestedQuery, d.SuggestedYear = suggestionFor(it)
	var poster, backdrop, libPath string
	if err := a.rd.QueryRowContext(ctx, `SELECT i.overview, i.poster, i.backdrop, COALESCE(l.path, ''), `+catalog.SortAdded+`
		FROM items i LEFT JOIN libraries l ON l.id = i.library_id WHERE i.id = ?`, id).
		Scan(&d.Overview, &poster, &backdrop, &libPath, &d.AddedAt); err != nil {
		a.internal(w, err)
		return
	}
	if libPath != "" {
		d.LibraryName = filepath.Base(libPath)
	}
	d.Poster, d.Backdrop = a.adminImageURL(poster), a.adminImageURL(backdrop)
	var err error
	d.SubtitleLanguages = a.subtitleLanguagesOn(ctx)
	if d.SubtitleLanguages == nil {
		d.SubtitleLanguages = []string{}
	}
	if it.Kind == "movie" {
		var files map[int64][]catalog.File
		if files, err = a.catalog.FilesOf(ctx, []int64{id}); err == nil {
			d.Files = adminFiles(files[id])
			d.DurationS = playedDuration(files[id])
			var fs map[int64]*fileSubs
			if fs, err = a.loadFileSubs(ctx, fileIDsOf(files)); err == nil {
				attachSubtitles(d.Files, fs)
				d.SubtitleStatus, _ = playedSubtitleStatus(files[id], fs, d.SubtitleLanguages)
			}
		}
	} else {
		d.Seasons, err = a.adminSeasons(ctx, id, d.SubtitleLanguages)
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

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
	err := a.rd.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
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
	rating, ok := parseAge(b.Rating, tmdb.RatingAges())
	if !ok || b.Rating == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidRating,
			"rating must be "+agesText(tmdb.RatingAges())+" (an age of GET /rating-systems), or null")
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

// setItemKids: PUT /admin/api/v1/items/{id}/kids {kidsOverride} sets
// whether a movie or series is for children by hand: true shows it to
// profiles that see only titles for children, false hides it from them,
// null lets its genres decide again. Seasons and episodes go with their
// series.
func (a *API) setItemKids(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		KidsOverride json.RawMessage `json:"kidsOverride"`
	}
	if !decode(w, r, &b) {
		return
	}
	var v *bool
	if b.KidsOverride == nil || json.Unmarshal(b.KidsOverride, &v) != nil {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidKidsOverride, "kidsOverride must be true, false or null")
		return
	}
	var kind string
	err := a.rd.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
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
			"only movies and series are set as for children; seasons and episodes go with their series")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE items SET kids_override = ? WHERE id = ?`, v, id); err != nil {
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
// matches a movie or series and answers {itemId}: the movie or series that
// now holds it. That is id itself, unless the movie became a version of a
// movie of the library with the same match (the admin UI asked first) and
// was merged into it.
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
	err := a.rd.QueryRowContext(r.Context(), `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind)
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
		// The match is stored: the merge and its events finish even when
		// the admin closes the page.
		survivor := id
		if to, ok := a.MergeVersions(context.WithoutCancel(r.Context()), id)[id]; ok {
			survivor = to
		}
		writeJSON(w, http.StatusOK, map[string]int64{"itemId": survivor})
	case tmdb.IsNotFound(err):
		writeError(w, http.StatusNotFound, apierr.CodeTMDBIDNotFound, "this id does not exist at TMDB")
	case errors.Is(err, tmdb.ErrNoKey):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTMDBNoKey, err.Error())
	default:
		a.log.Warn("manual match failed", "item", id, "err", err)
		writeError(w, http.StatusBadGateway, apierr.CodeTMDBFailed, "matching failed; TMDB may be unreachable")
	}
}

// MergeVersions merges movies with the same TMDB match into one movie with
// versions (library.MergeMovieVersions): item 0 is the automatic merge
// after a scan, item > 0 follows the manual match of that movie and merges
// only its group. It records a versions_merged event for each merge and
// points running sessions of merged-away movies to their survivor. It
// returns the merged-away ids with their survivor; a failure is only
// logged.
func (a *API) MergeVersions(ctx context.Context, item int64) map[int64]int64 {
	merged, err := library.MergeMovieVersions(ctx, a.db, item)
	if err != nil && ctx.Err() == nil {
		a.log.Warn("merging movie versions failed", "err", err)
	}
	moved := library.Moved(merged)
	if len(moved) > 0 {
		a.mu.Lock()
		for sid, rec := range a.plays {
			if to, ok := moved[rec.itemID]; ok {
				// A copy: readers use records outside a.mu.
				cp := *rec
				cp.itemID = to
				a.plays[sid] = &cp
			}
		}
		a.mu.Unlock()
		a.counts.invalidate()
	}
	for _, m := range merged {
		a.log.Info("movie versions merged", "item", m.ItemID, "title", m.Title, "versions", m.Versions)
		if err := a.events.RecordVersionsMerged(ctx, m); err != nil {
			a.log.Warn("writing versions_merged event failed", "err", err)
		}
	}
	return moved
}
