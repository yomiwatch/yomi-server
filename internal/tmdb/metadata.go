package tmdb

import (
	"context"
	"errors"
	"fmt"
)

// ErrMetadataRefetchIncomplete is returned by RefetchMetadata when some
// lookups failed without an answer; they are in the failed list of the
// saved resume point, so a later call retries them.
var ErrMetadataRefetchIncomplete = errors.New("some titles could not be fetched again; they are retried later")

// RefetchMetadata fetches the texts of the matched movies and series of
// retry and with an id above after again in the current metadata language
// (after it changed), in order of id (the Matcher's lock is held per
// item): the title, overview, poster and logo of the movie or series, and
// the names and overviews of its matched seasons and episodes. An image
// whose TMDB source did not change is kept, not downloaded again. The
// original language and genres of the movie or series are stored too. Which
// TMDB title an item is matched to never changes, nor do its age rating,
// year, backdrop and stills. A lookup that fails without an answer (also
// of one season) keeps the old text and puts the item in the failed list;
// a title TMDB no longer knows is left alone. Then the names and overviews
// of the collections are fetched again (one lookup each). save is called with the
// resume point and the failed items (see Matcher.refetch). Its progress
// is MetadataRefetchProgress. Returns how many movies and series it
// fetched; ErrMetadataRefetchIncomplete when lookups failed.
func (m *Matcher) RefetchMetadata(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error) {
	n, err := m.refetchTexts(ctx, after, retry, save)
	if err != nil && !errors.Is(err, ErrMetadataRefetchIncomplete) {
		return n, err
	}
	if cerr := m.refetchCollections(ctx); cerr != nil && (err == nil || !errors.Is(cerr, ErrMetadataRefetchIncomplete)) {
		err = cerr
	}
	return n, err
}

// refetchTexts is RefetchMetadata's pass over the movies and series.
func (m *Matcher) refetchTexts(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error) {
	return m.refetch(ctx, after, retry, save, &m.metadataProg, func(ctx context.Context, it unrated) (bool, error) {
		err := m.refetchItem(ctx, it)
		switch {
		case err == nil, IsNotFound(err):
			return false, nil
		case transient(ctx, err):
			// 5xx, transport, this request timed out, an image that
			// could not be downloaded: retried later.
			return true, nil
		default:
			return false, err
		}
	}, ErrMetadataRefetchIncomplete)
}

// transient reports whether err (not nil) is a failure without an answer
// after which other items can go on: not fatal, or a timeout of this
// request while ctx itself is still live.
func transient(ctx context.Context, err error) bool {
	return (errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil) || !fatal(err)
}

// MetadataRefetchProgress reports the current (or last) RefetchMetadata
// run: done of total movies and series, and whether it is still running.
func (m *Matcher) MetadataRefetchProgress() (done, total int, running bool) {
	m.progMu.Lock()
	defer m.progMu.Unlock()
	return m.metadataProg.done, m.metadataProg.total, m.metadataProg.running
}

// refetchItem fetches the texts of one movie or series (and its seasons
// and episodes), its original language and genres again. A season that fails
// does not stop the others; the first error is returned.
func (m *Matcher) refetchItem(ctx context.Context, it unrated) error {
	kind := tmdbKind(it.kind)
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
	imgs := map[string]string{"poster": m.c.ImageURL(sizePoster, first(im.Poster(lang), d.PosterPath))}
	if err == nil {
		imgs["logo"] = m.c.ImageURL(sizeLogo, im.Logo(lang))
	}
	stored, err := m.storeTexts(ctx, it.id, it.tmdbID, d.Title, d.Overview, lang, imgs)
	if err != nil || !stored {
		return err
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE items SET original_language = ? WHERE id = ? AND tmdb_id = ?`,
		d.OriginalLanguage, it.id, it.tmdbID); err != nil {
		return fmt.Errorf("store original language: %w", err)
	}
	if err := m.storeGenres(ctx, it.id, it.tmdbID, d.Genres); err != nil {
		return err
	}
	if kind == "movie" {
		return nil
	}
	return m.refetchSeasons(ctx, it.id, it.tmdbID, lang)
}

// refetchSeasons fetches the names and overviews of the matched seasons
// and episodes of series seriesID (TMDB series tvID) again.
func (m *Matcher) refetchSeasons(ctx context.Context, seriesID, tvID int64, lang string) error {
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
		err := m.refetchSeason(ctx, tvID, s.id, s.number, s.tmdbID, lang)
		if err == nil || IsNotFound(err) {
			continue
		}
		if !transient(ctx, err) {
			return err
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Matcher) refetchSeason(ctx context.Context, tvID, seasonID int64, number int, tmdbID int64, lang string) error {
	sd, err := m.c.Season(ctx, tvID, number)
	if err != nil {
		return err
	}
	if sd.ID == tmdbID {
		if _, err := m.storeTexts(ctx, seasonID, tmdbID, sd.Name, sd.Overview, lang, nil); err != nil {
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
			e.Name, SortTitle(e.Name, lang), e.Overview, seasonID, e.Number, e.ID); err != nil {
			return fmt.Errorf("store episode: %w", err)
		}
	}
	return nil
}

// storeTexts stores title (kept when empty, sorted for language lang),
// overview and images (column → URL, "" = none) on item id, only while it
// is matched to tmdbID; stored is false when it no longer is. An image
// whose source did not change is kept. New images are downloaded first; on
// an error the item stays unchanged.
func (m *Matcher) storeTexts(ctx context.Context, id, tmdbID int64, title, overview, lang string, imgs map[string]string) (stored bool, err error) {
	old, found, err := m.storedImages(ctx, `id = ? AND tmdb_id = ?`, id, tmdbID)
	if err != nil || !found {
		return false, err
	}
	got, fetched, err := m.fetchImages(ctx, id, imgs, old, true, true)
	if err != nil {
		return false, err
	}
	q := `UPDATE items SET title = CASE WHEN ?1 = '' THEN title ELSE ?1 END,
		sort_title = CASE WHEN ?1 = '' THEN sort_title ELSE ?2 END, overview = ?3`
	args := []any{title, SortTitle(title, lang), overview}
	for _, col := range imageColumnList {
		if g, ok := got[col]; ok {
			args = append(args, g.key, g.src)
			q += fmt.Sprintf(", %s = ?%d, %s_src = ?%d", col, len(args)-1, col, len(args))
		}
	}
	args = append(args, id, tmdbID)
	res, err := m.db.ExecContext(ctx, q+fmt.Sprintf(" WHERE id = ?%d AND tmdb_id = ?%d", len(args)-1, len(args)), args...)
	if err != nil {
		m.removeNew(got)
		return false, fmt.Errorf("store item: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 { // matched to another title meanwhile
		m.removeNew(got)
		return false, nil
	}
	m.removeReplaced(old, got)
	if fetched {
		m.imagesChanged()
	}
	return true, nil
}
