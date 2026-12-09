package tmdb

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ensureCollection returns the collections row of ref (NULL for nil),
// creating it the first time: name and overview from TMDB's /collection
// (in the metadata language, en-US filling gaps), images from
// /collection/{id}/images by language (collectionImages), or from ref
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
	imgs, err := m.collectionImages(ctx, ref.ID, first(cd.PosterPath, ref.PosterPath), first(cd.BackdropPath, ref.BackdropPath))
	if err != nil {
		return sql.NullInt64{}, err
	}
	got, fetched, err := m.fetchImages(ctx, ref.ID, imgs, nil, false, false)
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

// collectionsKey is the settings key of the collection lookups' state.
const collectionsKey = "collections_backfill"

// maxCollectionFailures is how many collection lookups in a row may fail
// without an answer before a pass stops (TMDB is probably down).
const maxCollectionFailures = 5

// collState is where the collection lookups stand: BackfillCollections has
// checked the matched movies up to After, and Pending are movies whose
// lookup failed without an answer, retried by the next BackfillCollections
// and after each enrichment round.
type collState struct {
	After   int64   `json:"after"`
	Pending []int64 `json:"pending,omitempty"`
}

func (m *Matcher) loadCollState(ctx context.Context) (collState, error) {
	var st collState
	var v string
	err := m.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, collectionsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("read collection lookup state: %w", err)
	}
	if err := json.Unmarshal([]byte(v), &st); err != nil {
		return collState{}, nil // unreadable: start over
	}
	return st, nil
}

func (m *Matcher) saveCollState(ctx context.Context, st collState) error {
	b, _ := json.Marshal(st)
	if _, err := m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, collectionsKey, string(b)); err != nil {
		return fmt.Errorf("store collection lookup state: %w", err)
	}
	return nil
}

// setCollectionPending adds movie id to (or removes it from) the pending
// collection lookups. The caller holds m.mu.
func (m *Matcher) setCollectionPending(ctx context.Context, id int64, pending bool) error {
	st, err := m.loadCollState(ctx)
	if err != nil {
		return err
	}
	has := slices.Contains(st.Pending, id)
	switch {
	case pending && !has:
		st.Pending = append(st.Pending, id)
	case !pending && has:
		st.Pending = slices.DeleteFunc(st.Pending, func(p int64) bool { return p == id })
	default:
		return nil
	}
	return m.saveCollState(ctx, st)
}

// lookUpCollection links matched movie it to its collection (none: NULL),
// while it is still matched to the same title. The caller holds m.mu.
func (m *Matcher) lookUpCollection(ctx context.Context, it unrated) (linked bool, err error) {
	ref, err := m.c.MovieCollection(ctx, it.tmdbID)
	if err != nil {
		return false, err
	}
	coll, err := m.ensureCollection(ctx, ref)
	if err != nil {
		return false, err
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE items SET collection_id = ? WHERE id = ? AND tmdb_id = ?`,
		coll, it.id, it.tmdbID); err != nil {
		return false, fmt.Errorf("store collection: %w", err)
	}
	return coll.Valid, nil
}

// collectionPass looks up the collections of items, holding m.mu per item
// unless locked (the caller holds it). A movie TMDB no longer knows counts
// as done. It stops at an error after which going on is pointless, and
// after maxCollectionFailures lookups in a row failed without an answer
// (full). Every outcome is recorded with done or failed.
func (m *Matcher) collectionPass(ctx context.Context, items []unrated, locked bool,
	done func(it unrated, linked bool) error, failed func(it unrated, err error) error) (full bool, err error) {
	row := 0
	for _, it := range items {
		if !locked {
			m.mu.Lock()
		}
		linked, err := m.lookUpCollection(ctx, it)
		switch {
		case err == nil, IsNotFound(err):
			row = 0
			err = done(it, linked)
		case !transient(ctx, err):
		default:
			row++
			err = failed(it, err)
		}
		if !locked {
			m.mu.Unlock()
		}
		if err != nil {
			return false, err
		}
		if row >= maxCollectionFailures {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	return false, nil
}

// matchedMovies returns the matched movies of ids, in order of id.
func (m *Matcher) matchedMovies(ctx context.Context, ids []int64) ([]unrated, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return m.matchedItems(ctx, `kind = 'movie' AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) ORDER BY id`, args...)
}

// BackfillCollections looks up the collections of the matched movies
// (those matched before collections were stored), in order of id, holding
// the Matcher's lock per movie; requests go at the client's rate limit.
// It first retries the pending movies (failed earlier), then goes on after
// the movies it checked before, so a retry does not look a movie up again.
// A movie TMDB no longer knows is skipped. A lookup that fails without an
// answer makes the movie pending; after five in a row the pass stops. The
// call fails while movies are pending, so the upgrade task that runs it is
// retried at the next start. A missing key or a cancelled ctx stops it.
func (m *Matcher) BackfillCollections(ctx context.Context) error {
	// update reloads, changes and saves the state; the caller holds m.mu,
	// which enrichment also holds for its changes, so none get lost.
	update := func(f func(st *collState)) (collState, error) {
		st, err := m.loadCollState(ctx)
		if err != nil {
			return st, err
		}
		f(&st)
		return st, m.saveCollState(ctx, st)
	}
	locked := func(f func(st *collState)) (collState, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return update(f)
	}
	checked, linked := 0, 0
	var lastErr error
	done := func(it unrated, l bool) error {
		checked++
		if l {
			linked++
		}
		_, err := update(func(st *collState) {
			st.Pending = slices.DeleteFunc(st.Pending, func(p int64) bool { return p == it.id })
			st.After = max(st.After, it.id)
		})
		return err
	}
	failed := func(it unrated, err error) error {
		checked++
		lastErr = err
		_, uerr := update(func(st *collState) {
			if !slices.Contains(st.Pending, it.id) {
				st.Pending = append(st.Pending, it.id)
			}
			st.After = max(st.After, it.id)
		})
		return uerr
	}
	finish := func(err error) error {
		st, lerr := locked(func(*collState) {})
		if err == nil {
			err = lerr
		}
		m.logger().Info("collections looked up", "movies", checked, "inCollection", linked,
			"pending", len(st.Pending), "lastErr", lastErr)
		if err == nil && len(st.Pending) > 0 {
			err = fmt.Errorf("the collections of %d movies could not be looked up (last: %v)", len(st.Pending), lastErr)
		}
		return err
	}

	st, err := locked(func(*collState) {})
	if err != nil {
		return err
	}
	retry, err := m.matchedMovies(ctx, st.Pending)
	if err != nil {
		return err
	}
	if len(retry) < len(st.Pending) { // drop the movies that are no longer matched
		gone := slices.DeleteFunc(slices.Clone(st.Pending), func(p int64) bool {
			return slices.ContainsFunc(retry, func(it unrated) bool { return it.id == p })
		})
		if st, err = locked(func(st *collState) {
			st.Pending = slices.DeleteFunc(st.Pending, func(p int64) bool { return slices.Contains(gone, p) })
		}); err != nil {
			return err
		}
	}
	if full, err := m.collectionPass(ctx, retry, false, done, failed); err != nil || full {
		return finish(err)
	}
	for {
		if st, err = locked(func(*collState) {}); err != nil {
			return finish(err)
		}
		page, err := m.matchedItems(ctx, `kind = 'movie' AND collection_id IS NULL AND id > ? ORDER BY id LIMIT ?`, st.After, refetchPageSize)
		if err != nil {
			return finish(err)
		}
		if len(page) == 0 {
			return finish(nil)
		}
		if full, err := m.collectionPass(ctx, page, false, done, failed); err != nil || full {
			return finish(err)
		}
	}
}

// retryPendingCollections looks up the collections of the pending movies
// again (after an enrichment round; the caller holds m.mu). Lookups that
// fail stay pending; only an error after which going on is pointless is
// returned.
func (m *Matcher) retryPendingCollections(ctx context.Context) error {
	st, err := m.loadCollState(ctx)
	if err != nil || len(st.Pending) == 0 {
		return err
	}
	items, err := m.matchedMovies(ctx, st.Pending)
	if err != nil {
		return err
	}
	// In the order of the list: movies that failed go to its end, so a few
	// that keep failing do not starve the others.
	slices.SortFunc(items, func(a, b unrated) int {
		return cmp.Compare(slices.Index(st.Pending, a.id), slices.Index(st.Pending, b.id))
	})
	var failedIDs []int64
	pos := 0
	_, err = m.collectionPass(ctx, items, true,
		func(unrated, bool) error { pos++; return nil },
		func(it unrated, _ error) error { pos++; failedIDs = append(failedIDs, it.id); return nil })
	keep := []int64{}
	for _, it := range items[pos:] { // not tried: stay pending, first
		keep = append(keep, it.id)
	}
	st.Pending = append(keep, failedIDs...)
	if serr := m.saveCollState(ctx, st); err == nil {
		err = serr
	}
	return err
}

// refetchCollections fetches the name, overview, poster and backdrop of
// every collection again in the current metadata language (refetchCollection,
// holding the Matcher's lock per collection). A collection TMDB no longer
// knows keeps its texts and images; lookups that fail without an answer
// make it ErrMetadataRefetchIncomplete.
func (m *Matcher) refetchCollections(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT id, tmdb_id FROM collections ORDER BY id`)
	if err != nil {
		return fmt.Errorf("look up collections: %w", err)
	}
	var cols [][2]int64
	for rows.Next() {
		var c [2]int64
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			rows.Close()
			return err
		}
		cols = append(cols, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	failed := 0
	for _, c := range cols {
		m.mu.Lock()
		err := m.refetchCollection(ctx, c[0], c[1])
		m.mu.Unlock()
		switch {
		case err == nil, IsNotFound(err):
		case !transient(ctx, err):
			return err
		default:
			failed++
		}
	}
	if failed > 0 {
		return ErrMetadataRefetchIncomplete
	}
	return nil
}

// collectionImages gives the poster and backdrop URLs of collection
// tmdbID: chosen by language from its images (Images.Poster and
// Images.Backdrop), else poster and backdrop, TMDB's own pick. TMDB's pick
// for a collection without a poster in the metadata language is the most
// voted one in any language, often German. A collection TMDB does not know
// keeps poster and backdrop.
func (m *Matcher) collectionImages(ctx context.Context, tmdbID int64, poster, backdrop string) (map[string]string, error) {
	im, err := m.c.Images(ctx, "collection", tmdbID)
	if err != nil && !IsNotFound(err) {
		return nil, err
	}
	lang := m.c.Language()
	return map[string]string{
		"poster":   m.c.ImageURL(sizePoster, first(im.Poster(lang), poster)),
		"backdrop": m.c.ImageURL(sizeBackdrop, first(im.Backdrop(lang), backdrop)),
	}, nil
}

// refetchCollection fetches the name, overview, poster and backdrop of
// collection id (TMDB tmdbID) again. An image whose TMDB source did not
// change is kept; a TMDB answer without a poster or backdrop keeps the
// stored one. The caller holds m.mu.
func (m *Matcher) refetchCollection(ctx context.Context, id, tmdbID int64) error {
	cd, err := m.c.Collection(ctx, tmdbID)
	if err != nil {
		return err
	}
	imgs, err := m.collectionImages(ctx, tmdbID, cd.PosterPath, cd.BackdropPath)
	if err != nil {
		return err
	}
	old := map[string]storedImage{}
	var o [4]string
	if err := m.db.QueryRowContext(ctx, `SELECT poster, poster_src, backdrop, backdrop_src FROM collections WHERE id = ?`, id).
		Scan(&o[0], &o[1], &o[2], &o[3]); err != nil {
		return fmt.Errorf("look up collection: %w", err)
	}
	old["poster"], old["backdrop"] = storedImage{o[0], o[1]}, storedImage{o[2], o[3]}
	for col, u := range imgs {
		if u == "" { // nothing better: keep what is stored
			delete(imgs, col)
		}
	}
	got, fetched, err := m.fetchImages(ctx, id, imgs, old, true, true)
	if err != nil {
		return err
	}
	q := `UPDATE collections SET name = CASE WHEN ?1 = '' THEN name ELSE ?1 END, overview = ?2`
	args := []any{cd.Name, cd.Overview}
	for _, col := range []string{"poster", "backdrop"} {
		if g, ok := got[col]; ok {
			args = append(args, g.key, g.src)
			q += fmt.Sprintf(", %s = ?%d, %s_src = ?%d", col, len(args)-1, col, len(args))
		}
	}
	args = append(args, id)
	if _, err := m.db.ExecContext(ctx, q+fmt.Sprintf(" WHERE id = ?%d", len(args)), args...); err != nil {
		m.removeNew(got)
		return fmt.Errorf("store collection: %w", err)
	}
	m.removeReplaced(old, got)
	if fetched {
		m.imagesChanged()
	}
	return nil
}
