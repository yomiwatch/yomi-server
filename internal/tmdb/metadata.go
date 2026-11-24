package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrMetadataRefetchIncomplete is returned by RefetchMetadata when some
// lookups failed without an answer; the saved resume point lies before the
// first of them, so a later call retries them.
var ErrMetadataRefetchIncomplete = errors.New("some titles could not be fetched again; they are retried later")

// RefetchMetadata fetches the texts of the matched movies and series with
// an id above after again in the current metadata language (after it
// changed), in order of id and in batches of 50 (the Matcher's lock is
// released between batches): the title, overview, poster and logo of the
// movie or series, and the names and overviews of its matched seasons and
// episodes. Which TMDB title an item is matched to never changes, nor do
// its age rating, year, backdrop and stills. A lookup that fails without
// an answer keeps the old text; a title TMDB no longer knows is left
// alone. After each batch save is called with the resume point: the id
// after which a later call continues, kept before the first failed item.
// Its progress is MetadataRefetchProgress. Returns how many movies and
// series it fetched; ErrMetadataRefetchIncomplete when lookups failed.
func (m *Matcher) RefetchMetadata(ctx context.Context, after int64, save func(after int64) error) (int, error) {
	defer m.imagesChanged()
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND id > ?`, after).Scan(&total); err != nil {
		return 0, fmt.Errorf("count matched items: %w", err)
	}
	var gen int
	m.setProgress(func() {
		m.mdGen++
		gen = m.mdGen
		m.mdDone, m.mdTotal, m.mdRunning = 0, total, true
	})
	// A run that ends after a newer one started leaves its progress alone.
	defer m.setProgress(func() {
		if m.mdGen == gen {
			m.mdRunning = false
		}
	})
	step := func() {
		m.setProgress(func() {
			if m.mdGen == gen {
				m.mdDone++
			}
		})
	}
	done := 0
	var firstFailed int64 // 0: none
	for {
		n, last, failed, err := m.metadataBatch(ctx, after, step)
		done += n
		if failed != 0 && firstFailed == 0 {
			firstFailed = failed
		}
		if err != nil {
			return done, err
		}
		if n == 0 {
			break
		}
		after = last
		resume := after
		if firstFailed != 0 {
			resume = firstFailed - 1
		}
		if err := save(resume); err != nil {
			return done, fmt.Errorf("save the resume point: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return done, err
		}
	}
	if firstFailed != 0 {
		return done, ErrMetadataRefetchIncomplete
	}
	return done, nil
}

// MetadataRefetchProgress reports the current (or last) RefetchMetadata
// run: done of total movies and series, and whether it is still running.
func (m *Matcher) MetadataRefetchProgress() (done, total int, running bool) {
	m.progMu.Lock()
	defer m.progMu.Unlock()
	return m.mdDone, m.mdTotal, m.mdRunning
}

// metadataBatch fetches at most backfillBatchSize matched items after id
// after again; last is the highest id done, failed the first id whose
// lookup failed without an answer (0: none).
func (m *Matcher) metadataBatch(ctx context.Context, after int64, step func()) (done int, last, failed int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.c.HasKey() {
		return 0, 0, 0, ErrNoKey
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND id > ?
		ORDER BY id LIMIT ?`, after, backfillBatchSize)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("look up matched items: %w", err)
	}
	var items []unrated
	for rows.Next() {
		var u unrated
		if err := rows.Scan(&u.id, &u.kind, &u.tmdbID); err != nil {
			rows.Close()
			return 0, 0, 0, err
		}
		items = append(items, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, 0, err
	}
	for _, it := range items {
		err := m.refetchItem(ctx, it)
		switch {
		case err == nil, IsNotFound(err):
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil, !fatal(err):
			// Transient (5xx, transport, this request timed out, an
			// image that could not be downloaded): retried later.
			if failed == 0 {
				failed = it.id
			}
		default:
			return done, last, failed, err
		}
		done++
		last = it.id
		step()
	}
	return done, last, failed, nil
}

// refetchItem fetches the texts of one movie or series (and its seasons
// and episodes) again. A season that fails does not stop the others; the
// first error is returned.
func (m *Matcher) refetchItem(ctx context.Context, it unrated) error {
	kind := "movie"
	if it.kind == "series" {
		kind = "tv"
	}
	lang := m.c.Language()
	var d Details
	var err error
	if kind == "movie" {
		d, err = m.c.Movie(ctx, it.tmdbID)
	} else {
		d, err = m.c.TV(ctx, it.tmdbID)
	}
	if err != nil {
		return err
	}
	im, err := m.c.Images(ctx, kind, it.tmdbID)
	if err != nil && !IsNotFound(err) {
		return err
	}
	imgs := map[string]string{"poster": m.c.ImageURL(sizePoster, d.PosterPath)}
	if err == nil {
		imgs["logo"] = m.c.ImageURL(sizeLogo, im.Logo(lang))
	}
	stored, err := m.storeTexts(ctx, it.id, it.tmdbID, d.Title, d.Overview, imgs)
	if err != nil || !stored || kind == "movie" {
		return err
	}
	return m.refetchSeasons(ctx, it.id, it.tmdbID)
}

// refetchSeasons fetches the names and overviews of the matched seasons
// and episodes of series seriesID (TMDB series tvID) again.
func (m *Matcher) refetchSeasons(ctx context.Context, seriesID, tvID int64) error {
	rows, err := m.db.QueryContext(ctx, `SELECT id, season, tmdb_id FROM items
		WHERE parent_id = ? AND kind = 'season' AND season IS NOT NULL AND tmdb_id IS NOT NULL ORDER BY season`, seriesID)
	if err != nil {
		return fmt.Errorf("look up seasons: %w", err)
	}
	type season struct {
		id     int64
		number int
		tmdbID int64
	}
	var seasons []season
	for rows.Next() {
		var s season
		if err := rows.Scan(&s.id, &s.number, &s.tmdbID); err != nil {
			rows.Close()
			return err
		}
		seasons = append(seasons, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var firstErr error
	for _, s := range seasons {
		err := m.refetchSeason(ctx, tvID, s.id, s.number, s.tmdbID)
		if err == nil || IsNotFound(err) {
			continue
		}
		if fatal(err) {
			return err
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Matcher) refetchSeason(ctx context.Context, tvID, seasonID int64, number int, tmdbID int64) error {
	sd, err := m.c.Season(ctx, tvID, number)
	if err != nil {
		return err
	}
	if sd.ID == tmdbID {
		if _, err := m.storeTexts(ctx, seasonID, tmdbID, sd.Name, sd.Overview, nil); err != nil {
			return err
		}
	}
	for _, e := range sd.Episodes {
		// Only matched episodes of this season, and only while they are
		// matched to this TMDB episode.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET
			title = CASE WHEN ?1 = '' THEN title ELSE ?1 END,
			sort_title = CASE WHEN ?1 = '' THEN sort_title ELSE ?2 END,
			overview = ?3
			WHERE parent_id = ?4 AND kind = 'episode' AND episode = ?5 AND tmdb_id = ?6`,
			e.Name, SortTitle(e.Name), e.Overview, seasonID, e.Number, e.ID); err != nil {
			return fmt.Errorf("store episode: %w", err)
		}
	}
	return nil
}

// storeTexts stores title (kept when empty), overview and images (column →
// URL, "" = none) on item id, only while it is matched to tmdbID; stored
// is false when it no longer is. Images are downloaded first; on an error
// the item stays unchanged.
func (m *Matcher) storeTexts(ctx context.Context, id, tmdbID int64, title, overview string, imgs map[string]string) (stored bool, err error) {
	var old [4]string
	err = m.db.QueryRowContext(ctx, `SELECT poster, backdrop, logo, still FROM items WHERE id = ? AND tmdb_id = ?`, id, tmdbID).
		Scan(&old[0], &old[1], &old[2], &old[3])
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up item: %w", err)
	}
	oldByCol := map[string]string{"poster": old[0], "backdrop": old[1], "logo": old[2], "still": old[3]}
	keys, fetched, err := m.fetchImages(ctx, id, imgs, true)
	if err != nil {
		return false, err
	}
	removeNew := func() {
		for _, k := range keys {
			m.img.Remove(k)
		}
	}
	q := `UPDATE items SET title = CASE WHEN ?1 = '' THEN title ELSE ?1 END,
		sort_title = CASE WHEN ?1 = '' THEN sort_title ELSE ?2 END, overview = ?3`
	args := []any{title, SortTitle(title), overview}
	for _, col := range []string{"poster", "backdrop", "logo", "still"} {
		if k, ok := keys[col]; ok {
			args = append(args, k)
			q += fmt.Sprintf(", %s = ?%d", col, len(args))
		}
	}
	args = append(args, id, tmdbID)
	res, err := m.db.ExecContext(ctx, q+fmt.Sprintf(" WHERE id = ?%d AND tmdb_id = ?%d", len(args)-1, len(args)), args...)
	if err != nil {
		removeNew()
		return false, fmt.Errorf("store item: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 { // matched to another title meanwhile
		removeNew()
		return false, nil
	}
	for col, k := range keys {
		if o := oldByCol[col]; o != "" && o != k {
			m.img.Remove(o)
		}
	}
	if fetched {
		m.imagesChanged()
	}
	return true, nil
}
