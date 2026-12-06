// Package library holds maintenance of the library contents that spans
// several items.
package library

import (
	"context"
	"database/sql"
	"fmt"
)

// Merged describes one movie that took over the files of duplicates.
type Merged struct {
	LibraryID, ItemID int64
	Title             string
	Versions          int // files on the survivor afterwards
}

// MergeMovieVersions merges movies of the same library with the same TMDB
// match (unrecognized ones excepted) into the one with the lowest id: files
// move over, watch progress and favorites are combined per profile, and a
// manual age rating is kept when the survivor has none. Each group is one
// transaction.
func MergeMovieVersions(ctx context.Context, d *sql.DB) ([]Merged, error) {
	rows, err := d.QueryContext(ctx, `SELECT library_id, tmdb_id FROM items
		WHERE kind = 'movie' AND tmdb_id IS NOT NULL AND status <> 'unrecognized'
		GROUP BY library_id, tmdb_id HAVING COUNT(*) > 1 ORDER BY library_id, tmdb_id`)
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
	for _, g := range groups {
		m, err := mergeGroup(ctx, d, g.lib, g.tmdb)
		if err != nil {
			return out, fmt.Errorf("merge movies of tmdb %d: %w", g.tmdb, err)
		}
		if m != nil {
			out = append(out, *m)
		}
	}
	return out, nil
}

func mergeGroup(ctx context.Context, d *sql.DB, lib, tmdb int64) (*Merged, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM items
		WHERE kind = 'movie' AND library_id = ? AND tmdb_id = ? AND status <> 'unrecognized' ORDER BY id`, lib, tmdb)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) < 2 {
		return nil, nil
	}
	keep := ids[0]
	for _, other := range ids[1:] {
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
			`UPDATE items SET
				rating_override = COALESCE(rating_override, (SELECT rating_override FROM items WHERE id = ?2)),
				added_at = MIN(added_at, (SELECT added_at FROM items WHERE id = ?2))
				WHERE id = ?1`,
			`DELETE FROM items WHERE id = ?2`,
		}
		for _, q := range stmts {
			if _, err := tx.ExecContext(ctx, q, keep, other); err != nil {
				return nil, err
			}
		}
	}
	m := Merged{LibraryID: lib, ItemID: keep}
	if err := tx.QueryRowContext(ctx, `SELECT title, (SELECT COUNT(*) FROM files WHERE item_id = items.id)
		FROM items WHERE id = ?`, keep).Scan(&m.Title, &m.Versions); err != nil {
		return nil, err
	}
	return &m, tx.Commit()
}
