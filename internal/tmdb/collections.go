package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ensureCollection returns the collections row of ref (NULL for nil),
// creating it the first time: name, overview and images from TMDB's
// /collection (in the metadata language, en-US filling gaps), or from ref
// itself when TMDB does not know the collection. An existing row is not
// looked up again. The caller holds m.mu.
func (m *Matcher) ensureCollection(ctx context.Context, ref *CollectionRef) (sql.NullInt64, error) {
	if ref == nil || ref.ID == 0 {
		return sql.NullInt64{}, nil
	}
	var id int64
	err := m.db.QueryRowContext(ctx, `SELECT id FROM collections WHERE tmdb_id = ?`, ref.ID).Scan(&id)
	if err == nil {
		return sql.NullInt64{Int64: id, Valid: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return sql.NullInt64{}, fmt.Errorf("look up collection: %w", err)
	}
	cd, err := m.c.Collection(ctx, ref.ID)
	if IsNotFound(err) {
		cd = CollectionDetails{}
	} else if err != nil {
		return sql.NullInt64{}, err
	}
	got, fetched, err := m.fetchImages(ctx, ref.ID, map[string]string{
		"poster":   m.c.ImageURL(sizePoster, first(cd.PosterPath, ref.PosterPath)),
		"backdrop": m.c.ImageURL(sizeBackdrop, first(cd.BackdropPath, ref.BackdropPath)),
	}, nil, false, false)
	if err != nil {
		return sql.NullInt64{}, err
	}
	poster, backdrop := got["poster"], got["backdrop"]
	err = m.db.QueryRowContext(ctx, `INSERT INTO collections(tmdb_id, name, overview, poster, poster_src, backdrop, backdrop_src)
		VALUES(?, ?, ?, ?, ?, ?, ?) RETURNING id`, ref.ID, first(cd.Name, ref.Name), cd.Overview,
		poster.key, poster.src, backdrop.key, backdrop.src).Scan(&id)
	if err != nil {
		m.removeNew(got)
		return sql.NullInt64{}, fmt.Errorf("store collection: %w", err)
	}
	if fetched {
		m.imagesChanged()
	}
	return sql.NullInt64{Int64: id, Valid: true}, nil
}

// BackfillCollections looks up the collection of every matched movie
// without one (movies matched before collections were stored), in order of
// id, holding the Matcher's lock per movie; requests go at the client's
// rate limit. A movie TMDB no longer knows is skipped; a lookup that fails
// without an answer is counted and the others go on, and the call then
// fails, so the upgrade task that runs it is retried at the next start
// (movies that got a collection are not looked up again). A missing key or
// a cancelled ctx stops it.
func (m *Matcher) BackfillCollections(ctx context.Context) error {
	var after int64
	failed := 0
	for {
		page, err := m.matchedItems(ctx, `kind = 'movie' AND collection_id IS NULL AND id > ? ORDER BY id LIMIT ?`, after, refetchPageSize)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, it := range page {
			err := m.backfillCollection(ctx, it)
			switch {
			case err == nil, IsNotFound(err):
			case !transient(ctx, err):
				return err
			default:
				failed++
				m.logger().Warn("looking up a movie's collection failed", "item", it.id, "err", err)
			}
			after = it.id
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("the collections of %d movies could not be looked up", failed)
	}
	return nil
}

func (m *Matcher) backfillCollection(ctx context.Context, it unrated) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ref, err := m.c.MovieCollection(ctx, it.tmdbID)
	if err != nil {
		return err
	}
	coll, err := m.ensureCollection(ctx, ref)
	if err != nil || !coll.Valid {
		return err
	}
	// Only while the movie is still matched to this title.
	if _, err := m.db.ExecContext(ctx, `UPDATE items SET collection_id = ? WHERE id = ? AND tmdb_id = ?`,
		coll, it.id, it.tmdbID); err != nil {
		return fmt.Errorf("store collection: %w", err)
	}
	return nil
}
