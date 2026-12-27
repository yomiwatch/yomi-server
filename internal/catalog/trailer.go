package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TrailerTitle is what a YouTube trailer of a movie or series needs.
type TrailerTitle struct {
	Kind   string // movie or series
	TMDBID int64  // 0 when not matched
	// Key is the stored YouTube key ("" for none); not Looked up: never
	// asked TMDB.
	Key      string
	LookedUp bool
}

// TrailerTitle reads the trailer data of a movie or series; ErrNotFound
// for an unknown item or another kind.
func (c *Catalog) TrailerTitle(ctx context.Context, itemID int64) (TrailerTitle, error) {
	var t TrailerTitle
	var tmdbID sql.NullInt64
	var key sql.NullString
	err := c.rd.QueryRowContext(ctx, `SELECT kind, tmdb_id, trailer_key FROM items WHERE id = ? AND kind IN ('movie', 'series')`, itemID).
		Scan(&t.Kind, &tmdbID, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("read trailer key: %w", err)
	}
	t.TMDBID, t.Key, t.LookedUp = tmdbID.Int64, key.String, key.Valid
	return t, nil
}

// SetTrailerKey stores the YouTube key of a movie's or series' trailer
// ("" for none).
func (c *Catalog) SetTrailerKey(ctx context.Context, itemID int64, key string) error {
	if _, err := c.db.ExecContext(ctx, `UPDATE items SET trailer_key = ? WHERE id = ?`, key, itemID); err != nil {
		return fmt.Errorf("store trailer key: %w", err)
	}
	return nil
}
