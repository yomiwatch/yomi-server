// Package library holds maintenance of the library contents that spans
// several items.
package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/yomiwatch/yomi-server/internal/scan"
)

// Merged describes one movie that took over the files of duplicates.
type Merged struct {
	LibraryID, ItemID int64
	Title             string
	Versions          int          // files on the survivor afterwards
	From              []MergedFrom // the movies merged into it, by id
}

// MergedFrom is a movie that was merged away: its old id and the files
// that moved to the survivor (enough to split the versions again later).
type MergedFrom struct {
	ItemID  int64
	FileIDs []int64
}

// Moved maps the id of every merged-away movie to its survivor.
func Moved(ms []Merged) map[int64]int64 {
	out := map[int64]int64{}
	for _, m := range ms {
		for _, f := range m.From {
			out[f.ItemID] = m.ItemID
		}
	}
	return out
}

// MergeMovieVersions merges movies of the same library with the same TMDB
// match (unrecognized ones excepted) into the one with the lowest id: files
// move over, watch progress and favorites are combined per profile, a
// manual age rating is kept when the survivor has none, and the survivor's
// status follows its files again. Each group is one transaction; a group
// that fails does not stop the others (the errors are joined).
//
// With item 0 the merge is automatic (after a scan): only movies whose file
// names all carry the same, known year (scan.ParseMoviePath, relative to
// the library folder) merge, so a remake TMDB mixed up stays apart. With
// item > 0 it follows a manual match of that movie, which the administrator
// confirmed: only that movie's group merges, years are not compared.
func MergeMovieVersions(ctx context.Context, d *sql.DB, item int64) ([]Merged, error) {
	q := `SELECT library_id, tmdb_id FROM items
		WHERE kind = 'movie' AND tmdb_id IS NOT NULL AND status <> 'unrecognized'
		GROUP BY library_id, tmdb_id HAVING COUNT(*) > 1 ORDER BY library_id, tmdb_id`
	var args []any
	if item > 0 {
		q = `SELECT library_id, tmdb_id FROM items
			WHERE id = ? AND kind = 'movie' AND tmdb_id IS NOT NULL AND status <> 'unrecognized'`
		args = append(args, item)
	}
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	type group struct{ lib, tmdb int64 }
	var groups []group
	for rows.Next() {
		var g group
		if err := rows.Scan(&g.lib, &g.tmdb); err != nil {
			rows.Close()
			return nil, err
		}
		groups = append(groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Merged
	var errs []error
	for _, g := range groups {
		ms, err := mergeGroup(ctx, d, g.lib, g.tmdb, item == 0)
		if err != nil {
			errs = append(errs, fmt.Errorf("merge movies of tmdb %d: %w", g.tmdb, err))
			continue
		}
		out = append(out, ms...)
	}
	return out, errors.Join(errs...)
}

func mergeGroup(ctx context.Context, d *sql.DB, lib, tmdb int64, auto bool) ([]Merged, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := int64s(ctx, tx, `SELECT id FROM items
		WHERE kind = 'movie' AND library_id = ? AND tmdb_id = ? AND status <> 'unrecognized' ORDER BY id`, lib, tmdb)
	if err != nil {
		return nil, err
	}
	parts := [][]int64{ids}
	if auto {
		if parts, err = byYear(ctx, tx, lib, ids); err != nil {
			return nil, err
		}
	}
	var out []Merged
	for _, p := range parts {
		if len(p) < 2 {
			continue
		}
		m, err := mergeInto(ctx, tx, p[0], p[1:])
		if err != nil {
			return nil, err
		}
		m.LibraryID = lib
		out = append(out, m)
	}
	return out, tx.Commit()
}

// byYear splits ids (in order) into groups of movies whose files all carry
// the same, known year in their name; movies without one are left out.
func byYear(ctx context.Context, tx *sql.Tx, lib int64, ids []int64) ([][]int64, error) {
	var root string
	if err := tx.QueryRowContext(ctx, `SELECT path FROM libraries WHERE id = ?`, lib).Scan(&root); err != nil {
		return nil, err
	}
	index := map[int][]int64{}
	var years []int
	for _, id := range ids {
		paths, err := texts(ctx, tx, `SELECT path FROM files WHERE item_id = ?`, id)
		if err != nil {
			return nil, err
		}
		year := 0
		for i, p := range paths {
			y := 0
			if rel, err := filepath.Rel(root, p); err == nil {
				y = scan.ParseMoviePath(filepath.ToSlash(rel)).Year
			}
			if i > 0 && y != year {
				y = 0
			}
			if year = y; year == 0 {
				break
			}
		}
		if year == 0 {
			continue
		}
		if _, ok := index[year]; !ok {
			years = append(years, year)
		}
		index[year] = append(index[year], id)
	}
	out := make([][]int64, 0, len(years))
	for _, y := range years {
		out = append(out, index[y])
	}
	return out, nil
}

// mergeInto moves the movies others into keep.
func mergeInto(ctx context.Context, tx *sql.Tx, keep int64, others []int64) (Merged, error) {
	m := Merged{ItemID: keep}
	for _, other := range others {
		files, err := int64s(ctx, tx, `SELECT id FROM files WHERE item_id = ? ORDER BY id`, other)
		if err != nil {
			return m, err
		}
		m.From = append(m.From, MergedFrom{ItemID: other, FileIDs: files})
		stmts := []string{
			`UPDATE files SET item_id = ?1 WHERE item_id = ?2`,
			// progress: fold the other's row into the survivor's, or move it.
			`INSERT OR IGNORE INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at)
				SELECT profile_id, ?1, position_s, duration_s, watched, updated_at FROM progress WHERE item_id = ?2`,
			`UPDATE progress SET
				position_s = CASE WHEN progress.watched = 0 AND o.watched = 0 AND o.position_s > progress.position_s THEN o.position_s ELSE progress.position_s END,
				duration_s = CASE WHEN progress.watched = 0 AND o.watched = 0 AND o.position_s > progress.position_s THEN o.duration_s ELSE progress.duration_s END,
				watched = MAX(progress.watched, o.watched),
				updated_at = MAX(progress.updated_at, o.updated_at)
				FROM (SELECT * FROM progress WHERE item_id = ?2) AS o
				WHERE progress.item_id = ?1 AND progress.profile_id = o.profile_id`,
			`INSERT OR IGNORE INTO favorites(profile_id, item_id, added_at)
				SELECT profile_id, ?1, added_at FROM favorites WHERE item_id = ?2`,
			`UPDATE favorites SET added_at = MIN(favorites.added_at, o.added_at)
				FROM (SELECT * FROM favorites WHERE item_id = ?2) AS o
				WHERE favorites.item_id = ?1 AND favorites.profile_id = o.profile_id`,
			`INSERT OR IGNORE INTO continue_hidden(profile_id, item_id, hidden_at)
				SELECT profile_id, ?1, hidden_at FROM continue_hidden WHERE item_id = ?2`,
			`UPDATE continue_hidden SET hidden_at = MAX(continue_hidden.hidden_at, o.hidden_at)
				FROM (SELECT * FROM continue_hidden WHERE item_id = ?2) AS o
				WHERE continue_hidden.item_id = ?1 AND continue_hidden.profile_id = o.profile_id`,
			// track choices: the other's moves over unless the survivor
			// has a choice for that profile that is at least as new.
			`INSERT OR REPLACE INTO track_choices(profile_id, title_id, audio_language, subtitle_language, updated_at)
				SELECT o.profile_id, ?1, o.audio_language, o.subtitle_language, o.updated_at FROM track_choices o
				WHERE o.title_id = ?2 AND NOT EXISTS (SELECT 1 FROM track_choices k
					WHERE k.profile_id = o.profile_id AND k.title_id = ?1 AND k.updated_at >= o.updated_at)`,
			`DELETE FROM track_choices WHERE title_id = ?2`,
			`UPDATE items SET
				rating_override = COALESCE(rating_override, (SELECT rating_override FROM items WHERE id = ?2)),
				added_at = MIN(added_at, (SELECT added_at FROM items WHERE id = ?2))
				WHERE id = ?1`,
			`DELETE FROM items WHERE id = ?2`,
		}
		for _, q := range stmts {
			if _, err := tx.ExecContext(ctx, q, keep, other); err != nil {
				return m, err
			}
		}
	}
	// The survivor is matched, so its status is 'ok' unless no version
	// plays (the rule of the scanner's refreshStatus).
	if _, err := tx.ExecContext(ctx, `UPDATE items SET status = CASE
		WHEN EXISTS (SELECT 1 FROM files WHERE item_id = ?1 AND problem = '') THEN 'ok' ELSE 'problem' END
		WHERE id = ?1`, keep); err != nil {
		return m, err
	}
	err := tx.QueryRowContext(ctx, `SELECT title, (SELECT COUNT(*) FROM files WHERE item_id = items.id)
		FROM items WHERE id = ?`, keep).Scan(&m.Title, &m.Versions)
	return m, err
}

func int64s(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func texts(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
