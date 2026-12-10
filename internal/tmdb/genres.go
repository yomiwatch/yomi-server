package tmdb

import (
	"context"
	"fmt"
)

// storeGenres replaces the genres of movie or series id with gs (TMDB's
// order), only while the item is matched to tmdbID. The name of a genre
// is updated when TMDB gives one (an empty name keeps the stored one).
func (m *Matcher) storeGenres(ctx context.Context, id, tmdbID int64, gs []Genre) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store genres: %w", err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE id = ? AND tmdb_id = ?`, id, tmdbID).Scan(&n); err != nil {
		return fmt.Errorf("store genres: %w", err)
	}
	if n == 0 {
		return nil // matched to another title meanwhile
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_genres WHERE item_id = ?`, id); err != nil {
		return fmt.Errorf("store genres: %w", err)
	}
	for i, g := range gs {
		if g.ID <= 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO genres(id, name) VALUES(?1, ?2)
			ON CONFLICT(id) DO UPDATE SET name = CASE WHEN ?2 = '' THEN name ELSE ?2 END`, g.ID, g.Name); err != nil {
			return fmt.Errorf("store genre: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO item_genres(item_id, genre_id, position) VALUES(?, ?, ?)`, id, g.ID, i); err != nil {
			return fmt.Errorf("store genre: %w", err)
		}
	}
	return tx.Commit()
}
