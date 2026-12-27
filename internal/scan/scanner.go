package scan

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/segments"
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
	// seriesKeys caches the series title each file path gives (see
	// seriesKey); guarded by scanMu, emptied at the start of each scan.
	seriesKeys map[string]string
	// numbers are the episode numbers set by hand, by file path, of the
	// library being scanned; guarded by scanMu, loaded once per scan.
	numbers map[string]epNumber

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

// writeSettle is how many seconds a video file must have been left alone
// before a scan probes it: a younger file is taken to be still written. A
// modification time in the future (a clock that is off) does not count.
const writeSettle = 10

type foundFile struct {
	path, rel   string
	size, mtime int64
	sidecars    []subs.Sidecar // subtitle files next to the video, from the walk
	trailer     bool           // a trailer (IsTrailerPath), not a movie or episode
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
	err = s.apply(ctx, libraryID, kind, root, found, known, true, func(done int) {
		s.setProgress(libraryID, Progress{Phase: PhaseProbing, Done: done, Total: len(found)})
	}, &res)
	return res, err
}

// apply brings the database in line with found: it probes new and changed
// files (and files with a problem), records their subtitle files, and
// removes the known files that were not found, with the items left empty.
// known holds the files the scan is about; apply empties it. Trailer files
// are no movies or episodes (a known file that is one now is removed as
// such): they are stored after the rest (syncTrailers), and with full the
// stored trailers of the library that were not found are removed.
func (s *Scanner) apply(ctx context.Context, libraryID int64, kind, root string, found []foundFile, known map[string]knownFile, full bool, onFile func(done int), res *Result) error {
	s.seriesKeys = map[string]string{}
	s.numbers = nil
	if kind != "movies" {
		var err error
		if s.numbers, err = s.loadNumbers(ctx, root); err != nil {
			return err
		}
	}
	var videos, trailers []foundFile
	for _, f := range found {
		if f.trailer {
			trailers = append(trailers, f)
		} else {
			videos = append(videos, f)
		}
	}
	now := s.now()
	for i, f := range videos {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, exists := known[f.path]
		delete(known, f.path)
		if age := now.Unix() - f.mtime; age >= 0 && age < writeSettle {
			// Probably still being written (copied): leave it as it is
			// (a new file is not added) until a later scan.
			onFile(i + 1)
			continue
		}
		if exists && !k.problem && k.size == f.size && k.mtime == f.mtime {
			// Sidecars can appear after the video.
			if err := s.syncSidecars(ctx, k.id, f.sidecars); err != nil {
				return err
			}
			onFile(i + 1)
			continue
		}
		probeJSON, problem := s.probe(ctx, f.path)
		if problem != "" {
			res.Problems++
		}
		fileID := k.id
		var err error
		if exists {
			err = s.updateFile(ctx, kind, k, f, probeJSON, problem)
			res.Updated++
		} else {
			err = s.addFile(ctx, libraryID, kind, root, f, probeJSON, problem)
			res.Added++
			if err == nil {
				err = s.db.QueryRowContext(ctx, `SELECT id FROM files WHERE path = ?`, f.path).Scan(&fileID)
			}
		}
		if err != nil {
			return err
		}
		if err := s.syncSidecars(ctx, fileID, f.sidecars); err != nil {
			return err
		}
		onFile(i + 1)
	}

	touched := map[int64]bool{}
	for _, k := range known {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, k.id); err != nil {
			return fmt.Errorf("remove file: %w", err)
		}
		touched[k.itemID] = true
		res.Removed++
	}
	// A removed version can change whether the movie plays.
	for id := range touched {
		if err := s.refreshAfterRemoval(ctx, kind, root, id); err != nil {
			return err
		}
	}
	if err := s.pruneItems(ctx, libraryID); err != nil {
		return err
	}
	return s.syncTrailers(ctx, libraryID, kind, root, trailers, full, func(done int) { onFile(len(videos) + done) })
}

// loadNumbers reads the episode numbers set by hand for the files below
// root.
func (s *Scanner) loadNumbers(ctx context.Context, root string) (map[string]epNumber, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, season, episode FROM episode_numbers WHERE path >= ? AND path < ?`,
		root+string(filepath.Separator), root+string(filepath.Separator+1))
	if err != nil {
		return nil, fmt.Errorf("read episode numbers: %w", err)
	}
	defer rows.Close()
	out := map[string]epNumber{}
	for rows.Next() {
		var p string
		var n epNumber
		if err := rows.Scan(&p, &n.season, &n.episode); err != nil {
			return nil, err
		}
		out[p] = n
	}
	return out, rows.Err()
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
	return walkIn(root, root, mediaDir, true, onFile)
}

// walkIn is walk limited to dir, a folder inside root (or root itself),
// and with recursive false to the files directly in dir. Paths, rel and
// the symlink rules stay those of a walk of root. A dir reached through a
// symlink is an error: a walk of root does not follow symlinked folders.
func walkIn(root, dir, mediaDir string, recursive bool, onFile func(n int)) ([]foundFile, error) {
	relDir, err := filepath.Rel(root, dir)
	if err != nil || relDir == ".." || strings.HasPrefix(relDir, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("folder %s is outside the library %s", dir, root)
	}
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
	start := filepath.Join(resolved, relDir)
	if start != resolved {
		if real, err := filepath.EvalSymlinks(start); err != nil {
			return nil, fmt.Errorf("folder %s could not be read: %w", dir, err)
		} else if real != start {
			return nil, fmt.Errorf("folder %s is a symlink", dir)
		}
		if fi, err := os.Stat(start); err != nil {
			return nil, fmt.Errorf("folder %s could not be read: %w", dir, err)
		} else if !fi.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", dir)
		}
	}
	var out []foundFile
	// Subtitle files per folder (paths under root), matched to videos once
	// the walk is done: the walk reads every folder anyway.
	subFiles := map[string][]subs.Sidecar{}
	err = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != start && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p != start && d.IsDir() && !recursive {
			return filepath.SkipDir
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
		out = append(out, foundFile{path: filepath.Join(root, rel), rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime().Unix(),
			trailer: IsTrailerPath(filepath.ToSlash(rel))})
		onFile(len(out))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("folder %s could not be read: %w", dir, err)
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

// epNumber is a season and episode number set by hand (episode_numbers).
type epNumber struct{ season, episode int }

// place is place for the file at path, with the number stored for it
// (s.numbers) in a series library.
func (s *Scanner) place(libKind, rel, path string) placement {
	if n, ok := s.numbers[path]; ok && libKind != "movies" {
		return place(libKind, rel, &n)
	}
	return place(libKind, rel, nil)
}

// place determines where the file at rel (inside the library) belongs.
// num, a number set by hand, wins over the one in the file name of an
// episode; the series is the one the path gives either way.
func place(libKind, rel string, num *epNumber) placement {
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if libKind == "movies" {
		p := ParseMoviePath(rel)
		if p.Title == "" {
			return placement{kind: "movie", title: base, baseStatus: "unrecognized"}
		}
		return placement{kind: "movie", title: p.Title, year: p.Year, baseStatus: "ok"}
	}
	p := ParseEpisodePath(rel)
	if num != nil {
		series, year := p.Title, p.Year
		if !p.IsEpisode {
			series, year = folderSeries(rel)
		}
		return placement{
			kind: "episode", title: fmt.Sprintf("Episode %d", num.episode),
			season: num.season, episode: num.episode, baseStatus: "ok",
			series: series, seriesYear: year,
		}
	}
	if !p.IsEpisode {
		series, year := folderSeries(rel)
		return placement{kind: "episode", title: base, season: seasonFolder(rel), baseStatus: "unrecognized",
			series: series, seriesYear: year, placeholder: true}
	}
	return placement{
		kind: "episode", title: fmt.Sprintf("Episode %d", p.Episode),
		season: p.Season, episode: p.Episode, baseStatus: "ok",
		series: p.Title, seriesYear: p.Year,
	}
}

// folderSeries is the series title and year of an unrecognised episode
// file: its folder below the library root, cleaned as ParseEpisodePath
// cleans it ("Hawkeye (2021)" → "Hawkeye", 2021); a folder that cleans to
// nothing keeps its name. A file directly in the root: UnknownSeriesTitle.
func folderSeries(rel string) (string, int) {
	i := strings.IndexByte(rel, '/')
	if i <= 0 {
		return UnknownSeriesTitle, 0
	}
	top := rel[:i]
	if t, y := cleanTitle(seasonStripRe.ReplaceAllString(" "+top+" ", " ")); t != "" {
		return t, y
	}
	return top, 0
}

// seasonFolder is N of the nearest "Season N" folder above the file, or 0.
func seasonFolder(rel string) int {
	dirs, _ := splitRel(rel)
	for i := len(dirs) - 1; i >= 0; i-- {
		if m := seasonRe.FindStringSubmatch(dirs[i]); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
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

func (s *Scanner) addFile(ctx context.Context, lib int64, libKind, root string, f foundFile, probeJSON, problem string) error {
	pl := s.place(libKind, f.rel, f.path)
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
		itemID, err = s.episodeItem(ctx, tx, lib, root, f.path, pl, problem, now, nil)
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

// episodeItem finds or creates the series, season and episode item for
// the episode file at path, placed as pl. The series is the one of the
// file's folder below the library root (findSeriesInFolder), else the one
// with pl.series as its title. moving: ids of files that are being moved
// away from their item, which do not count for the folder's series.
func (s *Scanner) episodeItem(ctx context.Context, tx *sql.Tx, lib int64, root, path string, pl placement, problem string, now int64, moving map[int64]bool) (int64, error) {
	seriesStatus := "ok"
	if pl.placeholder {
		seriesStatus = "unrecognized"
	}
	var seriesID int64
	var err error
	if top := topFolder(root, path); top != root {
		seriesID, err = s.findSeriesInFolder(ctx, tx, lib, root, top, pl.series, moving)
	}
	if err == nil && seriesID == 0 {
		seriesID, err = findSeries(ctx, tx, lib, pl.series)
	}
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
		return insertItem(ctx, tx, "episode", seasonID, lib, pl.title, nil, pl.season, 0, status, now)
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

// findSeriesInFolder returns the series of the library that already has
// episode files under top (a folder directly below root) whose paths give
// the same series title as the new file (title, case-insensitive), or 0.
// It compares parsed file paths, not items.title, which enrichment
// rewrites; the title check keeps two series apart that share a folder
// (e.g. episodes of several shows in one "Season 1" folder). Of several
// candidates it takes a series that is not 'unrecognized', then the one
// with the most such files (not counting the files in moving), then the
// oldest.
func (s *Scanner) findSeriesInFolder(ctx context.Context, tx *sql.Tx, lib int64, root, top, title string, moving map[int64]bool) (int64, error) {
	// A range on files.path (its unique index) rather than LIKE: folder
	// names may hold % and _. Every path below top/ sorts before top0.
	prefix := top + string(filepath.Separator)
	end := top + string(filepath.Separator+1)
	rows, err := tx.QueryContext(ctx, `SELECT se.id, se.status, f.id, f.path FROM files f
		JOIN items e ON e.id = f.item_id JOIN items sn ON sn.id = e.parent_id JOIN items se ON se.id = sn.parent_id
		WHERE f.path >= ? AND f.path < ? AND e.kind = 'episode' AND se.kind = 'series' AND se.library_id = ?`, prefix, end, lib)
	if err != nil {
		return 0, fmt.Errorf("find series: %w", err)
	}
	defer rows.Close()
	type cand struct {
		recognized bool
		files      int
	}
	cands := map[int64]*cand{}
	for rows.Next() {
		var id, fileID int64
		var status, p string
		if err := rows.Scan(&id, &status, &fileID, &p); err != nil {
			return 0, err
		}
		if !strings.HasPrefix(p, prefix) || !strings.EqualFold(s.seriesKey(root, p), title) {
			continue
		}
		c := cands[id]
		if c == nil {
			c = &cand{recognized: status != "unrecognized"}
			cands[id] = c
		}
		if !moving[fileID] {
			c.files++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var best int64
	for id, c := range cands {
		if best == 0 {
			best = id
			continue
		}
		b := cands[best]
		if c.recognized != b.recognized {
			if c.recognized {
				best = id
			}
		} else if c.files != b.files {
			if c.files > b.files {
				best = id
			}
		} else if id < best {
			best = id
		}
	}
	return best, nil
}

// seriesKey is the series title the file at path (inside root) gives
// when it is placed, cached for the scan.
func (s *Scanner) seriesKey(root, path string) string {
	if k, ok := s.seriesKeys[path]; ok {
		return k
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}
	k := place("series", filepath.ToSlash(rel), nil).series
	if s.seriesKeys == nil {
		s.seriesKeys = map[string]string{}
	}
	s.seriesKeys[path] = k
	return k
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
		if err := segments.Forget(ctx, tx, k.id); err != nil {
			return fmt.Errorf("reset segments: %w", err)
		}
	}
	if err := refreshStatus(ctx, tx, k.itemID, s.place(libKind, f.rel, f.path).baseStatus); err != nil {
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
	if err := refreshStatus(ctx, tx, itemID, s.place(libKind, filepath.ToSlash(rel), p).baseStatus); err != nil {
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

// ErrBusy is returned by ScanTitle while a library is being scanned.
var ErrBusy = errors.New("a scan is running")

// ErrNotTitle is returned by ScanTitle for an item that is not a movie or
// series.
var ErrNotTitle = errors.New("not a movie or series")

// ScanTitle scans the folders of one movie or series, by the rules of a
// library scan:
//
//   - a movie: the folder of each of its files, without subfolders;
//   - a series: the folder below the library that holds its episodes, with
//     subfolders (episodes directly in the library root: only that folder).
//
// New files are added only from a folder of the title's own, not from the
// library root, where they would belong to other titles; files of other
// titles are left alone. A folder that is gone counts as empty, but only
// while the library root is readable and not empty (an unmounted share
// removes nothing). It does not wait for a library scan: it returns
// ErrBusy instead.
func (s *Scanner) ScanTitle(ctx context.Context, itemID int64) (Result, error) {
	var res Result
	if !s.scanMu.TryLock() {
		return res, ErrBusy
	}
	defer s.scanMu.Unlock()

	var itemKind, libKind, root string
	var lib int64
	err := s.db.QueryRowContext(ctx, `SELECT i.kind, i.library_id, l.kind, l.path FROM items i JOIN libraries l ON l.id = i.library_id WHERE i.id = ?`, itemID).
		Scan(&itemKind, &lib, &libKind, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return res, fmt.Errorf("item %d: %w", itemID, ErrNotTitle)
	}
	if err != nil {
		return res, fmt.Errorf("read item: %w", err)
	}
	if itemKind != "movie" && itemKind != "series" {
		return res, fmt.Errorf("item %d: %w", itemID, ErrNotTitle)
	}

	all, err := s.knownFiles(ctx, lib)
	if err != nil {
		return res, err
	}
	own, err := s.titleFiles(ctx, itemKind, itemID)
	if err != nil {
		return res, err
	}
	known := map[string]knownFile{}
	scopes := map[string]bool{} // folder → recursive
	for _, p := range own {
		k, ok := all[p]
		if !ok {
			continue
		}
		known[p] = k
		dir, recursive := filepath.Dir(p), false
		if itemKind == "series" {
			dir = topFolder(root, p)
			recursive = dir != root
		}
		scopes[dir] = recursive
	}
	if len(known) == 0 {
		return res, nil
	}

	seen := map[string]bool{}
	var found []foundFile
	for dir, recursive := range scopes {
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) && dir != root {
			if entries, rerr := os.ReadDir(root); rerr != nil || len(entries) == 0 {
				return res, fmt.Errorf("library folder %s is empty or unreadable; is it not mounted?", root)
			}
			continue
		}
		files, err := walkIn(root, dir, s.mediaDir, recursive, func(int) {})
		if err != nil {
			return res, err
		}
		for _, f := range files {
			_, mine := known[f.path]
			_, other := all[f.path]
			if seen[f.path] || !mine && (other || dir == root) {
				continue
			}
			seen[f.path] = true
			found = append(found, f)
		}
	}
	err = s.apply(ctx, lib, libKind, root, found, known, false, func(int) {}, &res)
	return res, err
}

// titleFiles returns the paths of the files of a movie, or of the episodes
// of a series.
func (s *Scanner) titleFiles(ctx context.Context, itemKind string, itemID int64) ([]string, error) {
	q := `SELECT path FROM files WHERE item_id = ?`
	if itemKind == "series" {
		q = `SELECT f.path FROM files f JOIN items e ON e.id = f.item_id JOIN items se ON se.id = e.parent_id WHERE se.parent_id = ?`
	}
	rows, err := s.db.QueryContext(ctx, q, itemID)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// topFolder is the folder directly below root that holds file, or root for
// a file directly in it.
func topFolder(root, file string) string {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return filepath.Dir(file)
	}
	if i := strings.IndexByte(rel, filepath.Separator); i > 0 {
		return filepath.Join(root, rel[:i])
	}
	return root
}

// ErrNotEpisode is returned by SetEpisodeNumber and ClearEpisodeNumber for
// an item that is not an episode.
var ErrNotEpisode = errors.New("not an episode")

// MaxEpisodeNumber is the highest season or episode number that can be set
// by hand.
const MaxEpisodeNumber = 9999

// SetEpisodeNumber gives the files of an episode item a season and episode
// number by hand: stored by file path (it wins over the file name in later
// scans, also after the file is removed and added again), and applied now.
// Each file moves to the episode with that number in the series of its
// folder (as a scan would place it; an episode that already has a file
// gets another version), and items left empty are removed. It returns the
// series and the episode that now hold the files. Watch progress of the old
// episode item is not carried over. Like ScanTitle it does not wait for a
// scan: ErrBusy.
func (s *Scanner) SetEpisodeNumber(ctx context.Context, episodeID int64, season, episode int) (seriesID, newEpisodeID int64, err error) {
	if season < 0 || season > MaxEpisodeNumber || episode < 1 || episode > MaxEpisodeNumber {
		return 0, 0, fmt.Errorf("invalid episode number S%dE%d", season, episode)
	}
	return s.renumber(ctx, episodeID, &epNumber{season: season, episode: episode})
}

// ClearEpisodeNumber removes the numbers set by hand for the files of an
// episode item and places them again by their file names (a placeholder
// episode when the name gives no number), as SetEpisodeNumber does. Nothing
// stored is not an error.
func (s *Scanner) ClearEpisodeNumber(ctx context.Context, episodeID int64) (seriesID, newEpisodeID int64, err error) {
	return s.renumber(ctx, episodeID, nil)
}

func (s *Scanner) renumber(ctx context.Context, episodeID int64, num *epNumber) (int64, int64, error) {
	if !s.scanMu.TryLock() {
		return 0, 0, ErrBusy
	}
	defer s.scanMu.Unlock()
	s.seriesKeys = map[string]string{}

	var itemKind, libKind, root string
	var lib int64
	err := s.db.QueryRowContext(ctx, `SELECT i.kind, i.library_id, l.kind, l.path FROM items i JOIN libraries l ON l.id = i.library_id WHERE i.id = ?`, episodeID).
		Scan(&itemKind, &lib, &libKind, &root)
	if errors.Is(err, sql.ErrNoRows) || err == nil && itemKind != "episode" {
		return 0, 0, fmt.Errorf("item %d: %w", episodeID, ErrNotEpisode)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("read item: %w", err)
	}
	type file struct {
		id            int64
		path, problem string
	}
	var files []file
	moving := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, problem FROM files WHERE item_id = ? ORDER BY id`, episodeID)
	if err != nil {
		return 0, 0, fmt.Errorf("read files: %w", err)
	}
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.id, &f.path, &f.problem); err != nil {
			rows.Close()
			return 0, 0, err
		}
		files = append(files, f)
		moving[f.id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	target := episodeID
	for i, f := range files {
		if num != nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO episode_numbers(path, season, episode) VALUES(?, ?, ?)
				ON CONFLICT(path) DO UPDATE SET season = excluded.season, episode = excluded.episode`, f.path, num.season, num.episode)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM episode_numbers WHERE path = ?`, f.path)
		}
		if err != nil {
			return 0, 0, fmt.Errorf("store episode number: %w", err)
		}
		rel, err := filepath.Rel(root, f.path)
		if err != nil {
			return 0, 0, fmt.Errorf("file %s is outside its library: %w", f.path, err)
		}
		pl := place(libKind, filepath.ToSlash(rel), num)
		ep, err := s.episodeItem(ctx, tx, lib, root, f.path, pl, f.problem, now, moving)
		if err != nil {
			return 0, 0, err
		}
		if ep != episodeID {
			if _, err := tx.ExecContext(ctx, `UPDATE files SET item_id = ? WHERE id = ?`, ep, f.id); err != nil {
				return 0, 0, fmt.Errorf("move file: %w", err)
			}
			if err := segments.Forget(ctx, tx, f.id); err != nil { // looked up by its old number
				return 0, 0, fmt.Errorf("reset segments: %w", err)
			}
		}
		if err := refreshStatus(ctx, tx, ep, pl.baseStatus); err != nil {
			return 0, 0, err
		}
		if i == 0 {
			target = ep
		}
	}
	var seriesID int64
	if err := tx.QueryRowContext(ctx, `SELECT sn.parent_id FROM items e JOIN items sn ON sn.id = e.parent_id WHERE e.id = ?`, target).Scan(&seriesID); err != nil {
		return 0, 0, fmt.Errorf("read series: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	// The old episode, and its season and series, when they are empty now.
	if err := s.pruneItems(ctx, lib); err != nil {
		return 0, 0, err
	}
	return seriesID, target, nil
}
