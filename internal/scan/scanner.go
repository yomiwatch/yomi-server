package scan

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

// Prober probes a file; in production a wrapper around probe.Run.
type Prober func(ctx context.Context, path string) (probe.Info, []byte, error)

// Result counts what a scan did. Problems counts the files that were
// probed during this scan and turned out to have a problem.
type Result struct {
	Added, Updated, Removed, Problems int
}

// Scanner walks library folders and keeps items and files up to date.
type Scanner struct {
	db     *sql.DB
	subs   *subs.Store
	prober Prober
	now    func() time.Time
	// mediaDir: library roots and the targets of symlinked files must be
	// inside it (after following symlinks). "" = only inside the root.
	mediaDir string

	scanMu sync.Mutex // one scan at a time

	progMu   sync.Mutex
	progress map[int64]Progress
}

// Scan phases in Progress.
const (
	PhaseQueued  = "queued"  // waiting for another library's scan
	PhaseWalking = "walking" // looking for video files; Done counts them, Total is 0
	PhaseProbing = "probing" // comparing and probing the found files: Done of Total
)

// Progress is where a running scan is.
type Progress struct {
	Phase       string
	Done, Total int
}

// UnknownSeriesTitle is the title of the placeholder series for episode
// files directly in the library root that could not be recognised.
const UnknownSeriesTitle = "Unknown"

var videoExts = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".ts": true, ".webm": true}

// IsVideoFile reports whether name has a video extension the scanner picks up.
func IsVideoFile(name string) bool { return videoExts[strings.ToLower(filepath.Ext(name))] }

// New creates a Scanner.
func New(db *sql.DB, prober func(ctx context.Context, path string) (probe.Info, []byte, error), now func() time.Time) *Scanner {
	return &Scanner{db: db, subs: subs.NewStore(db), prober: prober, now: now, progress: map[int64]Progress{}}
}

// SetMediaDir confines scans to dir (the container's media folder): a
// library root that resolves outside it is not scanned, and a symlinked
// file whose target is outside it is skipped. Without it, a symlinked file
// must point inside its library root. Call it before scanning.
func (s *Scanner) SetMediaDir(dir string) { s.mediaDir = dir }

// Progress returns the progress of each library being scanned (or
// waiting to be scanned) now.
func (s *Scanner) Progress() map[int64]Progress {
	s.progMu.Lock()
	defer s.progMu.Unlock()
	out := make(map[int64]Progress, len(s.progress))
	for k, v := range s.progress {
		out[k] = v
	}
	return out
}

func (s *Scanner) setProgress(lib int64, v Progress) {
	s.progMu.Lock()
	s.progress[lib] = v
	s.progMu.Unlock()
}

func (s *Scanner) clearProgress(lib int64) {
	s.progMu.Lock()
	delete(s.progress, lib)
	s.progMu.Unlock()
}

type foundFile struct {
	path, rel   string
	size, mtime int64
	sidecars    []subs.Sidecar // subtitle files next to the video, from the walk
}

type knownFile struct {
	id, itemID  int64
	size, mtime int64
	problem     bool
}

// ScanLibrary scans one library. If the folder is not (fully) readable,
// nothing is removed and an error is returned.
func (s *Scanner) ScanLibrary(ctx context.Context, libraryID int64) (Result, error) {
	s.setProgress(libraryID, Progress{Phase: PhaseQueued})
	defer s.clearProgress(libraryID)
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	var res Result
	var kind, root string
	err := s.db.QueryRowContext(ctx, `SELECT kind, path FROM libraries WHERE id = ?`, libraryID).Scan(&kind, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return res, fmt.Errorf("library %d does not exist", libraryID)
	}
	if err != nil {
		return res, fmt.Errorf("read library: %w", err)
	}

	s.setProgress(libraryID, Progress{Phase: PhaseWalking})
	found, err := walk(root, s.mediaDir, func(n int) { s.setProgress(libraryID, Progress{Phase: PhaseWalking, Done: n}) })
	if err != nil {
		return res, err
	}
	known, err := s.knownFiles(ctx, libraryID)
	if err != nil {
		return res, err
	}
	if len(found) == 0 && len(known) > 0 {
		return res, fmt.Errorf("library folder %s is empty; is it not mounted?", root)
	}
	s.setProgress(libraryID, Progress{Phase: PhaseProbing, Total: len(found)})

	for i, f := range found {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		k, exists := known[f.path]
		delete(known, f.path)
		if exists && !k.problem && k.size == f.size && k.mtime == f.mtime {
			// Sidecars can appear after the video.
			if err := s.syncSidecars(ctx, k.id, f.sidecars); err != nil {
				return res, err
			}
			s.setProgress(libraryID, Progress{Phase: PhaseProbing, Done: i + 1, Total: len(found)})
			continue
		}
		probeJSON, problem := s.probe(ctx, f.path)
		if problem != "" {
			res.Problems++
		}
		fileID := k.id
		if exists {
			err = s.updateFile(ctx, kind, k, f, probeJSON, problem)
			res.Updated++
		} else {
			err = s.addFile(ctx, libraryID, kind, f, probeJSON, problem)
			res.Added++
			if err == nil {
				err = s.db.QueryRowContext(ctx, `SELECT id FROM files WHERE path = ?`, f.path).Scan(&fileID)
			}
		}
		if err != nil {
			return res, err
		}
		if err := s.syncSidecars(ctx, fileID, f.sidecars); err != nil {
			return res, err
		}
		s.setProgress(libraryID, Progress{Phase: PhaseProbing, Done: i + 1, Total: len(found)})
	}

	touched := map[int64]bool{}
	for _, k := range known {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, k.id); err != nil {
			return res, fmt.Errorf("remove file: %w", err)
		}
		touched[k.itemID] = true
		res.Removed++
	}
	// A removed version can change whether the movie plays.
	for id := range touched {
		if err := s.refreshAfterRemoval(ctx, kind, root, id); err != nil {
			return res, err
		}
	}
	if err := s.pruneItems(ctx, libraryID); err != nil {
		return res, err
	}
	return res, nil
}

// syncSidecars records the subtitle files the walk found next to a video.
func (s *Scanner) syncSidecars(ctx context.Context, fileID int64, found []subs.Sidecar) error {
	if err := s.subs.SyncSidecars(ctx, fileID, found); err != nil {
		return fmt.Errorf("store subtitles: %w", err)
	}
	return nil
}

// walk collects all video files under root, skipping hidden files and
// folders (including macOS "._" files). A root that is a symlink is
// followed; the returned paths stay under the configured root. A root that
// resolves outside mediaDir is an error, and a symlinked file is only
// followed when its target is inside mediaDir (or, without mediaDir, inside
// the root), so a planted link cannot expose other files. onFile is called
// with the number of files found so far after each one.
func walk(root, mediaDir string, onFile func(n int)) ([]foundFile, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("folder %s could not be read: %w", root, err)
	}
	boundary := resolved
	if mediaDir != "" {
		if boundary, err = filepath.EvalSymlinks(mediaDir); err != nil {
			return nil, fmt.Errorf("media folder %s could not be read: %w", mediaDir, err)
		}
		if !within(boundary, resolved) {
			return nil, fmt.Errorf("folder %s is outside the media folder %s", root, mediaDir)
		}
	}
	if fi, err := os.Stat(resolved); err != nil {
		return nil, fmt.Errorf("folder %s could not be read: %w", root, err)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	var out []foundFile
	// Subtitle files per folder (paths under root), matched to videos once
	// the walk is done: the walk reads every folder anyway.
	subFiles := map[string][]subs.Sidecar{}
	err = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != resolved && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !videoExts[ext] {
			if subs.IsSubtitleExt(ext) {
				addSubtitle(subFiles, root, resolved, boundary, p, d)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			// Follow symlinks to files, but only to files inside the boundary.
			target, err := filepath.EvalSymlinks(p)
			if err != nil || !within(boundary, target) {
				return nil
			}
			info, err = os.Stat(target)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		rel, err := filepath.Rel(resolved, p)
		if err != nil {
			return err
		}
		out = append(out, foundFile{path: filepath.Join(root, rel), rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime().Unix()})
		onFile(len(out))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("folder %s could not be read: %w", root, err)
	}
	for i := range out {
		var cands []string
		for _, c := range subFiles[filepath.Dir(out[i].path)] {
			cands = append(cands, c.Path)
		}
		for _, sc := range subs.MatchSidecars(out[i].path, cands) {
			for _, c := range subFiles[filepath.Dir(out[i].path)] {
				if c.Path == sc.Path {
					sc.Mtime = c.Mtime
				}
			}
			out[i].sidecars = append(out[i].sidecars, sc)
		}
	}
	return out, nil
}

// addSubtitle records a subtitle file found by the walk. A symlink must
// point to a regular file inside the boundary, like a symlinked video; a
// file that cannot be stat'ed is skipped.
func addSubtitle(into map[string][]subs.Sidecar, root, resolved, boundary, p string, d fs.DirEntry) {
	info, err := d.Info()
	if err != nil {
		return
	}
	if d.Type()&fs.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(p)
		if err != nil || !within(boundary, target) {
			return
		}
		if info, err = os.Stat(target); err != nil {
			return
		}
	}
	if !info.Mode().IsRegular() {
		return
	}
	rel, err := filepath.Rel(resolved, p)
	if err != nil {
		return
	}
	out := filepath.Join(root, rel)
	into[filepath.Dir(out)] = append(into[filepath.Dir(out)], subs.Sidecar{Path: out, Mtime: info.ModTime().Unix()})
}

func (s *Scanner) knownFiles(ctx context.Context, lib int64) (map[string]knownFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.item_id, f.path, f.size, f.mtime, f.problem != '' FROM files f JOIN items i ON i.id = f.item_id WHERE i.library_id = ?`, lib)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	defer rows.Close()
	out := map[string]knownFile{}
	for rows.Next() {
		var k knownFile
		var p string
		if err := rows.Scan(&k.id, &k.itemID, &p, &k.size, &k.mtime, &k.problem); err != nil {
			return nil, err
		}
		out[p] = k
	}
	return out, rows.Err()
}

func (s *Scanner) probe(ctx context.Context, path string) (string, string) {
	info, raw, err := s.prober(ctx, path)
	if err != nil {
		return "", fmt.Sprintf("File could not be probed: %v", err)
	}
	if info.Video.Codec == "" {
		return string(raw), "No video stream found"
	}
	return string(raw), ""
}

// placement describes where a file belongs in the hierarchy.
type placement struct {
	kind        string // movie or episode
	title       string
	year        int
	season      int
	episode     int
	baseStatus  string // ok or unrecognized
	series      string // only for episodes
	seriesYear  int
	placeholder bool
}

func place(libKind, rel string) placement {
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if libKind == "movies" {
		p := ParseMoviePath(rel)
		if p.Title == "" {
			return placement{kind: "movie", title: base, baseStatus: "unrecognized"}
		}
		return placement{kind: "movie", title: p.Title, year: p.Year, baseStatus: "ok"}
	}
	p := ParseEpisodePath(rel)
	if !p.IsEpisode {
		series := UnknownSeriesTitle
		if i := strings.IndexByte(rel, '/'); i > 0 {
			series = rel[:i]
		}
		return placement{kind: "episode", title: base, baseStatus: "unrecognized", series: series, placeholder: true}
	}
	return placement{
		kind: "episode", title: fmt.Sprintf("Episode %d", p.Episode),
		season: p.Season, episode: p.Episode, baseStatus: "ok",
		series: p.Title, seriesYear: p.Year,
	}
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func statusFor(base, problem string) string {
	if problem != "" {
		return "problem"
	}
	return base
}

func (s *Scanner) addFile(ctx context.Context, lib int64, libKind string, f foundFile, probeJSON, problem string) error {
	pl := place(libKind, f.rel)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().Unix()

	var itemID int64
	if pl.kind == "movie" {
		if pl.baseStatus == "ok" {
			// A version of a movie that already has a file in this folder.
			itemID, err = findMovieInDir(ctx, tx, lib, pl, filepath.Dir(f.path))
		}
		if err == nil && itemID == 0 {
			itemID, err = insertItem(ctx, tx, "movie", nil, lib, pl.title, nullInt(pl.year), nil, nil, statusFor(pl.baseStatus, problem), now)
		}
	} else {
		itemID, err = s.episodeItem(ctx, tx, lib, pl, problem, now)
	}
	if err != nil {
		return err
	}
	langs, width := subs.ProbeColumns(probeJSON)
	if _, err := tx.ExecContext(ctx, `INSERT INTO files(item_id, path, size, mtime, probe_json, problem, sub_langs, video_width) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		itemID, f.path, f.size, f.mtime, probeJSON, problem, langs, width); err != nil {
		return fmt.Errorf("store file: %w", err)
	}
	if err := refreshStatus(ctx, tx, itemID, pl.baseStatus); err != nil {
		return err
	}
	return tx.Commit()
}

// findMovieInDir returns the movie of the library that already has a file
// directly in dir whose parsed title (case-insensitive) and year equal the
// new file's, or 0. It compares parsed file paths, not items.title/year,
// which enrichment rewrites.
func findMovieInDir(ctx context.Context, tx *sql.Tx, lib int64, pl placement, dir string) (int64, error) {
	var root string
	if err := tx.QueryRowContext(ctx, `SELECT path FROM libraries WHERE id = ?`, lib).Scan(&root); err != nil {
		return 0, fmt.Errorf("find movie: %w", err)
	}
	// A plain prefix compare (no LIKE: folder names may hold % and _);
	// files in subfolders are skipped below.
	prefix := dir + string(filepath.Separator)
	rows, err := tx.QueryContext(ctx, `SELECT i.id, f.path FROM items i JOIN files f ON f.item_id = i.id
		WHERE i.library_id = ? AND i.kind = 'movie' AND substr(f.path, 1, length(?2)) = ?2 ORDER BY i.id`, lib, prefix)
	if err != nil {
		return 0, fmt.Errorf("find movie: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return 0, err
		}
		if filepath.Dir(p) != dir {
			continue
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			continue
		}
		if q := ParseMoviePath(filepath.ToSlash(rel)); strings.EqualFold(q.Title, pl.title) && q.Year == pl.year {
			return id, nil
		}
	}
	return 0, rows.Err()
}

func (s *Scanner) episodeItem(ctx context.Context, tx *sql.Tx, lib int64, pl placement, problem string, now int64) (int64, error) {
	seriesStatus := "ok"
	if pl.placeholder {
		seriesStatus = "unrecognized"
	}
	seriesID, err := findSeries(ctx, tx, lib, pl.series)
	if err != nil {
		return 0, err
	}
	if seriesID == 0 {
		if seriesID, err = insertItem(ctx, tx, "series", nil, lib, pl.series, nullInt(pl.seriesYear), nil, nil, seriesStatus, now); err != nil {
			return 0, err
		}
	}
	var seasonID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM items WHERE parent_id = ? AND kind = 'season' AND season = ?`, seriesID, pl.season).Scan(&seasonID)
	if errors.Is(err, sql.ErrNoRows) {
		seasonID, err = insertItem(ctx, tx, "season", seriesID, lib, fmt.Sprintf("Season %d", pl.season), nil, pl.season, nil, "ok", now)
	}
	if err != nil {
		return 0, fmt.Errorf("find season: %w", err)
	}
	status := statusFor(pl.baseStatus, problem)
	if pl.placeholder {
		// Every unrecognised file gets its own episode, so it stays visible.
		return insertItem(ctx, tx, "episode", seasonID, lib, pl.title, nil, 0, 0, status, now)
	}
	var epID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM items WHERE parent_id = ? AND kind = 'episode' AND episode = ?`, seasonID, pl.episode).Scan(&epID)
	if errors.Is(err, sql.ErrNoRows) {
		return insertItem(ctx, tx, "episode", seasonID, lib, pl.title, nil, pl.season, pl.episode, status, now)
	}
	if err != nil {
		return 0, fmt.Errorf("find episode: %w", err)
	}
	return epID, nil
}

// findSeries looks up a series by title (case-insensitive) within the library.
func findSeries(ctx context.Context, tx *sql.Tx, lib int64, title string) (int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, title FROM items WHERE library_id = ? AND kind = 'series' ORDER BY id`, lib)
	if err != nil {
		return 0, fmt.Errorf("find series: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var t string
		if err := rows.Scan(&id, &t); err != nil {
			return 0, err
		}
		if strings.EqualFold(t, title) {
			return id, nil
		}
	}
	return 0, rows.Err()
}

func insertItem(ctx context.Context, tx *sql.Tx, kind string, parent any, lib int64, title string, year, season, episode any, status string, now int64) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO items(kind, parent_id, library_id, title, sort_title, year, season, episode, status, added_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, kind, parent, lib, title, strings.ToLower(title), year, season, episode, status, now)
	if err != nil {
		return 0, fmt.Errorf("store item: %w", err)
	}
	return res.LastInsertId()
}

func (s *Scanner) updateFile(ctx context.Context, libKind string, k knownFile, f foundFile, probeJSON, problem string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	langs, width := subs.ProbeColumns(probeJSON)
	if _, err := tx.ExecContext(ctx, `UPDATE files SET size = ?, mtime = ?, probe_json = ?, problem = ?, sub_langs = ?, video_width = ? WHERE id = ?`,
		f.size, f.mtime, probeJSON, problem, langs, width, k.id); err != nil {
		return fmt.Errorf("update file: %w", err)
	}
	if k.size != f.size || k.mtime != f.mtime {
		if err := subs.VideoReplaced(ctx, tx, k.id); err != nil {
			return fmt.Errorf("reset subtitle checks: %w", err)
		}
	}
	if err := refreshStatus(ctx, tx, k.itemID, place(libKind, f.rel).baseStatus); err != nil {
		return err
	}
	return tx.Commit()
}

// refreshStatus sets an item's status to 'problem' while none of its files
// plays (each has a problem; a broken version next to a good one is no
// problem of the movie), and to base otherwise. A base of 'unrecognized'
// (the file name was not understood) does not apply to an item that has
// been matched since (it has a tmdb_id): that stays 'ok'.
func refreshStatus(ctx context.Context, tx *sql.Tx, itemID int64, base string) error {
	_, err := tx.ExecContext(ctx, `UPDATE items SET status = CASE
		WHEN NOT EXISTS (SELECT 1 FROM files WHERE item_id = ?1 AND problem = '') THEN 'problem'
		WHEN ?2 = 'unrecognized' AND tmdb_id IS NOT NULL THEN 'ok'
		ELSE ?2 END WHERE id = ?1`, itemID, base)
	if err != nil {
		return fmt.Errorf("update status: %w", err)
	}
	return nil
}

// refreshAfterRemoval recomputes the status of an item that lost files, by
// one of the files it keeps (none: pruneItems removes it).
func (s *Scanner) refreshAfterRemoval(ctx context.Context, libKind, root string, itemID int64) error {
	var p string
	err := s.db.QueryRowContext(ctx, `SELECT path FROM files WHERE item_id = ? ORDER BY id LIMIT 1`, itemID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read file: %w", err)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := refreshStatus(ctx, tx, itemID, place(libKind, filepath.ToSlash(rel)).baseStatus); err != nil {
		return err
	}
	return tx.Commit()
}

// pruneItems removes items without files and without children, from the
// bottom up.
func (s *Scanner) pruneItems(ctx context.Context, lib int64) error {
	for _, kind := range []string{"episode", "movie", "season", "series"} {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM items WHERE library_id = ? AND kind = ?
			AND NOT EXISTS (SELECT 1 FROM files f WHERE f.item_id = items.id)
			AND NOT EXISTS (SELECT 1 FROM items c WHERE c.parent_id = items.id)`, lib, kind); err != nil {
			return fmt.Errorf("remove empty items: %w", err)
		}
	}
	return nil
}

// within reports whether child is parent or inside it (both cleaned,
// symlinks already resolved).
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
