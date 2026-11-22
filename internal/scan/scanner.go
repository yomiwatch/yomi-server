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

	"github.com/flowan/yomi-server/internal/probe"
)

// Prober onderzoekt een bestand; in productie een wrapper om probe.Run.
type Prober func(ctx context.Context, path string) (probe.Info, []byte, error)

// Result telt wat een scan heeft gedaan. Problems telt de bestanden die
// tijdens deze scan zijn onderzocht en een probleem opleverden.
type Result struct {
	Added, Updated, Removed, Problems int
}

// Scanner loopt bibliotheekmappen af en houdt items en bestanden bij.
type Scanner struct {
	db     *sql.DB
	prober Prober
	now    func() time.Time

	scanMu sync.Mutex // één scan tegelijk

	progMu   sync.Mutex
	progress map[int64]float64
}

var videoExts = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".ts": true, ".webm": true}

// New maakt een Scanner.
func New(db *sql.DB, prober func(ctx context.Context, path string) (probe.Info, []byte, error), now func() time.Time) *Scanner {
	return &Scanner{db: db, prober: prober, now: now, progress: map[int64]float64{}}
}

// Progress geeft per bibliotheek die nu gescand wordt de voortgang (0..1).
func (s *Scanner) Progress() map[int64]float64 {
	s.progMu.Lock()
	defer s.progMu.Unlock()
	out := make(map[int64]float64, len(s.progress))
	for k, v := range s.progress {
		out[k] = v
	}
	return out
}

func (s *Scanner) setProgress(lib int64, v float64) {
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
}

type knownFile struct {
	id, itemID  int64
	size, mtime int64
	problem     bool
}

// ScanLibrary scant één bibliotheek. Als de map niet (volledig) leesbaar is,
// wordt er niets verwijderd en een fout teruggegeven.
func (s *Scanner) ScanLibrary(ctx context.Context, libraryID int64) (Result, error) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	var res Result
	var kind, root string
	err := s.db.QueryRowContext(ctx, `SELECT kind, path FROM libraries WHERE id = ?`, libraryID).Scan(&kind, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return res, fmt.Errorf("bibliotheek %d bestaat niet", libraryID)
	}
	if err != nil {
		return res, fmt.Errorf("bibliotheek lezen: %w", err)
	}

	s.setProgress(libraryID, 0)
	defer s.clearProgress(libraryID)

	found, err := walk(root)
	if err != nil {
		return res, err
	}
	known, err := s.knownFiles(ctx, libraryID)
	if err != nil {
		return res, err
	}
	if len(found) == 0 && len(known) > 0 {
		return res, fmt.Errorf("bibliotheekmap %s is leeg — niet gekoppeld?", root)
	}

	for i, f := range found {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		k, exists := known[f.path]
		delete(known, f.path)
		if exists && !k.problem && k.size == f.size && k.mtime == f.mtime {
			s.setProgress(libraryID, float64(i+1)/float64(len(found)))
			continue
		}
		probeJSON, problem := s.probe(ctx, f.path)
		if problem != "" {
			res.Problems++
		}
		if exists {
			err = s.updateFile(ctx, kind, k, f, probeJSON, problem)
			res.Updated++
		} else {
			err = s.addFile(ctx, libraryID, kind, f, probeJSON, problem)
			res.Added++
		}
		if err != nil {
			return res, err
		}
		s.setProgress(libraryID, float64(i+1)/float64(len(found)))
	}

	for _, k := range known {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, k.id); err != nil {
			return res, fmt.Errorf("bestand verwijderen: %w", err)
		}
		res.Removed++
	}
	if err := s.pruneItems(ctx, libraryID); err != nil {
		return res, err
	}
	return res, nil
}

// walk verzamelt alle videobestanden onder root, zonder verborgen bestanden
// en mappen (ook macOS "._"-bestanden). Een root die een symlink is wordt
// gevolgd; de teruggegeven paden blijven onder de geconfigureerde root.
func walk(root string) ([]foundFile, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("map %s kon niet worden gelezen: %w", root, err)
	}
	if fi, err := os.Stat(resolved); err != nil {
		return nil, fmt.Errorf("map %s kon niet worden gelezen: %w", root, err)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s is geen map", root)
	}
	var out []foundFile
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
		if !videoExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			// Volg symlinks naar bestanden.
			info, err = os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		rel, err := filepath.Rel(resolved, p)
		if err != nil {
			return err
		}
		out = append(out, foundFile{path: filepath.Join(root, rel), rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime().Unix()})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("map %s kon niet worden gelezen: %w", root, err)
	}
	return out, nil
}

func (s *Scanner) knownFiles(ctx context.Context, lib int64) (map[string]knownFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.item_id, f.path, f.size, f.mtime, f.problem != '' FROM files f JOIN items i ON i.id = f.item_id WHERE i.library_id = ?`, lib)
	if err != nil {
		return nil, fmt.Errorf("bestanden lezen: %w", err)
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
		return "", fmt.Sprintf("Bestand kon niet worden onderzocht: %v", err)
	}
	if info.Video.Codec == "" {
		return string(raw), "Geen videospoor gevonden"
	}
	return string(raw), ""
}

// placement beschrijft waar een bestand in de hiërarchie hoort.
type placement struct {
	kind        string // film of aflevering
	title       string
	year        int
	season      int
	episode     int
	baseStatus  string // ok of niet_herkend
	serie       string // alleen voor afleveringen
	serieYear   int
	placeholder bool
}

func place(libKind, rel string) placement {
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if libKind == "films" {
		p := ParseMoviePath(rel)
		if p.Title == "" {
			return placement{kind: "film", title: base, baseStatus: "niet_herkend"}
		}
		return placement{kind: "film", title: p.Title, year: p.Year, baseStatus: "ok"}
	}
	p := ParseEpisodePath(rel)
	if !p.IsEpisode {
		serie := "Onbekend"
		if i := strings.IndexByte(rel, '/'); i > 0 {
			serie = rel[:i]
		}
		return placement{kind: "aflevering", title: base, baseStatus: "niet_herkend", serie: serie, placeholder: true}
	}
	return placement{
		kind: "aflevering", title: fmt.Sprintf("Aflevering %d", p.Episode),
		season: p.Season, episode: p.Episode, baseStatus: "ok",
		serie: p.Title, serieYear: p.Year,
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
		return "probleem"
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
	if pl.kind == "film" {
		itemID, err = insertItem(ctx, tx, "film", nil, lib, pl.title, nullInt(pl.year), nil, nil, statusFor(pl.baseStatus, problem), now)
	} else {
		itemID, err = s.episodeItem(ctx, tx, lib, pl, problem, now)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO files(item_id, path, size, mtime, probe_json, problem) VALUES(?, ?, ?, ?, ?, ?)`,
		itemID, f.path, f.size, f.mtime, probeJSON, problem); err != nil {
		return fmt.Errorf("bestand opslaan: %w", err)
	}
	if err := refreshStatus(ctx, tx, itemID, pl.baseStatus); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Scanner) episodeItem(ctx context.Context, tx *sql.Tx, lib int64, pl placement, problem string, now int64) (int64, error) {
	serieStatus := "ok"
	if pl.placeholder {
		serieStatus = "niet_herkend"
	}
	serieID, err := findSerie(ctx, tx, lib, pl.serie)
	if err != nil {
		return 0, err
	}
	if serieID == 0 {
		if serieID, err = insertItem(ctx, tx, "serie", nil, lib, pl.serie, nullInt(pl.serieYear), nil, nil, serieStatus, now); err != nil {
			return 0, err
		}
	}
	var seasonID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM items WHERE parent_id = ? AND kind = 'seizoen' AND season = ?`, serieID, pl.season).Scan(&seasonID)
	if errors.Is(err, sql.ErrNoRows) {
		seasonID, err = insertItem(ctx, tx, "seizoen", serieID, lib, fmt.Sprintf("Seizoen %d", pl.season), nil, pl.season, nil, "ok", now)
	}
	if err != nil {
		return 0, fmt.Errorf("seizoen zoeken: %w", err)
	}
	status := statusFor(pl.baseStatus, problem)
	if pl.placeholder {
		// Elk onherkend bestand krijgt een eigen aflevering, zodat het zichtbaar blijft.
		return insertItem(ctx, tx, "aflevering", seasonID, lib, pl.title, nil, 0, 0, status, now)
	}
	var epID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM items WHERE parent_id = ? AND kind = 'aflevering' AND episode = ?`, seasonID, pl.episode).Scan(&epID)
	if errors.Is(err, sql.ErrNoRows) {
		return insertItem(ctx, tx, "aflevering", seasonID, lib, pl.title, nil, pl.season, pl.episode, status, now)
	}
	if err != nil {
		return 0, fmt.Errorf("aflevering zoeken: %w", err)
	}
	return epID, nil
}

// findSerie zoekt een serie op titel (hoofdletterongevoelig) binnen de bibliotheek.
func findSerie(ctx context.Context, tx *sql.Tx, lib int64, title string) (int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, title FROM items WHERE library_id = ? AND kind = 'serie' ORDER BY id`, lib)
	if err != nil {
		return 0, fmt.Errorf("serie zoeken: %w", err)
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
		return 0, fmt.Errorf("item opslaan: %w", err)
	}
	return res.LastInsertId()
}

func (s *Scanner) updateFile(ctx context.Context, libKind string, k knownFile, f foundFile, probeJSON, problem string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE files SET size = ?, mtime = ?, probe_json = ?, problem = ? WHERE id = ?`,
		f.size, f.mtime, probeJSON, problem, k.id); err != nil {
		return fmt.Errorf("bestand bijwerken: %w", err)
	}
	if err := refreshStatus(ctx, tx, k.itemID, place(libKind, f.rel).baseStatus); err != nil {
		return err
	}
	return tx.Commit()
}

// refreshStatus zet de status van een item op 'probleem' zolang een van
// zijn bestanden een probleem heeft, en anders op base.
func refreshStatus(ctx context.Context, tx *sql.Tx, itemID int64, base string) error {
	_, err := tx.ExecContext(ctx, `UPDATE items SET status = CASE
		WHEN EXISTS (SELECT 1 FROM files WHERE item_id = ? AND problem != '') THEN 'probleem'
		ELSE ? END WHERE id = ?`, itemID, base, itemID)
	if err != nil {
		return fmt.Errorf("status bijwerken: %w", err)
	}
	return nil
}

// pruneItems verwijdert items zonder bestanden en zonder kinderen, van
// onder naar boven.
func (s *Scanner) pruneItems(ctx context.Context, lib int64) error {
	for _, kind := range []string{"aflevering", "film", "seizoen", "serie"} {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM items WHERE library_id = ? AND kind = ?
			AND NOT EXISTS (SELECT 1 FROM files f WHERE f.item_id = items.id)
			AND NOT EXISTS (SELECT 1 FROM items c WHERE c.parent_id = items.id)`, lib, kind); err != nil {
			return fmt.Errorf("lege items opruimen: %w", err)
		}
	}
	return nil
}
