package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/segments"
	"github.com/yomiwatch/yomi-server/internal/stills"
)

// Image sizes as they are downloaded from TMDB (images.Store adds resized
// WebP versions, see images.Widths).
const (
	sizePoster   = "w780"
	sizeBackdrop = "original"
	sizeLogo     = "original" // w500 is narrower than the 640 wide WebP
	sizeStill    = "original" // the TV wants a 960 wide still; w780 is narrower
)

// EnrichResult counts what an enrichment round did.
type EnrichResult struct {
	Matched  int // movies and series matched
	NotFound int // movies and series not recognised
	Failed   int // movies and series (or their seasons) that failed with an error; retried next round
	Episodes int // episodes filled in
}

// Matcher matches items to TMDB and stores metadata and images.
type Matcher struct {
	db  *sql.DB
	c   *Client
	img *images.Store
	mu  sync.Mutex

	backfillAfter int64 // BackfillRatings: highest item id tried in the current pass (under mu)

	countryMu sync.Mutex
	country   func() string // the rating country; see SetRatingCountry

	progMu              sync.Mutex
	progDone, progTotal int
	progRunning         bool
	// The own progress of RefetchRatings and RefetchMetadata, so they and
	// EnrichPending do not mix.
	ratingProg, metadataProg refetchProgress

	hookMu   sync.Mutex
	onImages func()       // see OnImages
	log      *slog.Logger // see SetLogger
}

// Progress reports the current (or last) EnrichPending run: how many of its
// movies, series and series with pending episodes are done, out of total,
// and whether it is still running.
func (m *Matcher) Progress() (done, total int, running bool) {
	m.progMu.Lock()
	defer m.progMu.Unlock()
	return m.progDone, m.progTotal, m.progRunning
}

func (m *Matcher) setProgress(f func()) {
	m.progMu.Lock()
	f()
	m.progMu.Unlock()
}

// SetRatingCountry sets where the Matcher reads the rating country (ISO
// 3166-1, e.g. "NL") from; without it, or when f returns an unsupported
// country, DefaultRatingCountry applies.
func (m *Matcher) SetRatingCountry(f func() string) {
	m.countryMu.Lock()
	m.country = f
	m.countryMu.Unlock()
}

func (m *Matcher) ratingCountry() string {
	m.countryMu.Lock()
	f := m.country
	m.countryMu.Unlock()
	if f != nil {
		if c := f(); SupportedRatingCountry(c) {
			return c
		}
	}
	return DefaultRatingCountry
}

// NewMatcher creates a Matcher.
func NewMatcher(db *sql.DB, c *Client, img *images.Store) *Matcher {
	return &Matcher{db: db, c: c, img: img, log: slog.New(slog.DiscardHandler)}
}

// OnImages sets f, called (it must not block) after images were
// downloaded and after every enrichment or rating re-fetch round, e.g. to
// nudge a VariantWorker.
func (m *Matcher) OnImages(f func()) {
	m.hookMu.Lock()
	m.onImages = f
	m.hookMu.Unlock()
}

func (m *Matcher) imagesChanged() {
	m.hookMu.Lock()
	f := m.onImages
	m.hookMu.Unlock()
	if f != nil {
		f()
	}
}

// SetLogger sets where the Matcher logs skipped images.
func (m *Matcher) SetLogger(l *slog.Logger) {
	m.hookMu.Lock()
	m.log = l
	m.hookMu.Unlock()
}

var errNotFound = errors.New("not found on TMDB")

// fatal reports errors after which continuing with other items is pointless.
func fatal(err error) bool {
	var ae *APIError
	return errors.Is(err, ErrNoKey) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ae) && ae.Status == http.StatusUnauthorized)
}

type pending struct {
	id    int64
	kind  string
	title string
	year  int
}

// EnrichPending matches movies and series without tmdb_id (status 'ok',
// with force also 'unrecognized'; never 'problem') and fills in seasons and
// episodes of matched series.
func (m *Matcher) EnrichPending(ctx context.Context, force bool) (EnrichResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.imagesChanged()
	var res EnrichResult
	if !m.c.HasKey() {
		return res, ErrNoKey
	}
	statuses := "('ok')"
	if force {
		statuses = "('ok', 'unrecognized')"
	}
	items, err := m.pendingItems(ctx, `SELECT id, kind, title, COALESCE(year, 0) FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NULL AND status IN `+statuses+` ORDER BY id`)
	if err != nil {
		return res, err
	}
	m.setProgress(func() { m.progDone, m.progTotal, m.progRunning = 0, len(items), true })
	defer m.setProgress(func() { m.progRunning = false })
	step := func() { m.setProgress(func() { m.progDone++ }) }
	for _, it := range items {
		err := m.matchItem(ctx, it)
		step()
		switch {
		case err == nil:
			res.Matched++
		case errors.Is(err, errNotFound):
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'unrecognized' WHERE id = ? AND status != 'problem'`, it.id); err != nil {
				return res, fmt.Errorf("store status: %w", err)
			}
			res.NotFound++
		case fatal(err):
			return res, err
		default:
			res.Failed++
		}
	}

	if err := m.retryPendingCollections(ctx); err != nil {
		return res, err
	}

	series, err := m.seriesWithPendingChildren(ctx, force)
	if err != nil {
		return res, err
	}
	m.setProgress(func() { m.progTotal += len(series) })
	for _, s := range series {
		n, err := m.enrichChildren(ctx, s[0], s[1], force)
		step()
		res.Episodes += n
		if err != nil {
			if fatal(err) {
				return res, err
			}
			res.Failed++
		}
	}
	return res, nil
}

// Assign manually matches a movie or series to tmdbID, fetches all
// metadata and images again and sets the status to 'ok' (a 'problem' with
// files stays).
func (m *Matcher) Assign(ctx context.Context, itemID, tmdbID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var kind string
	err := m.db.QueryRowContext(ctx, `SELECT kind FROM items WHERE id = ?`, itemID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("item not found")
	}
	if err != nil {
		return fmt.Errorf("look up item: %w", err)
	}
	switch kind {
	case "movie":
		return m.applyDetails(ctx, itemID, "movie", tmdbID)
	case "series":
		if err := m.applyDetails(ctx, itemID, "tv", tmdbID); err != nil {
			return err
		}
		// Seasons and episodes now belong to another series: fill them in again.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET tmdb_id = NULL,
			status = CASE WHEN status = 'unrecognized' THEN 'ok' ELSE status END
			WHERE (kind = 'season' AND parent_id = ? AND season IS NOT NULL)
			   OR (kind = 'episode' AND episode > 0 AND parent_id IN (SELECT id FROM items WHERE parent_id = ? AND kind = 'season'))`,
			itemID, itemID); err != nil {
			return fmt.Errorf("reset episodes: %w", err)
		}
		_, err := m.enrichChildren(ctx, itemID, tmdbID, true)
		return err
	default:
		return errors.New("only movies and series can be matched")
	}
}

func (m *Matcher) pendingItems(ctx context.Context, q string, args ...any) ([]pending, error) {
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("look up items: %w", err)
	}
	defer rows.Close()
	var out []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.kind, &p.title, &p.year); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// matchItem searches for a movie or series and stores the best hit.
func (m *Matcher) matchItem(ctx context.Context, it pending) error {
	search, kind := m.c.SearchMovie, "movie"
	if it.kind == "series" {
		search, kind = m.c.SearchTV, "tv"
	}
	results, err := search(ctx, it.title, it.year)
	if err == nil && len(results) == 0 && it.year > 0 {
		// The year in the file name is sometimes wrong: try without it.
		results, err = search(ctx, it.title, 0)
	}
	if err != nil {
		return err
	}
	best, ok := Pick(results, it.title, it.year)
	if !ok {
		return errNotFound
	}
	return m.applyDetails(ctx, it.id, kind, best.ID)
}

// applyDetails fetches details, images and the age rating of a movie or
// series and stores them on item id. The rating goes into items.rating; a
// manual rating_override is left alone.
func (m *Matcher) applyDetails(ctx context.Context, id int64, kind string, tmdbID int64) error {
	var d Details
	var err error
	if kind == "movie" {
		d, err = m.c.Movie(ctx, tmdbID)
	} else {
		d, err = m.c.TV(ctx, tmdbID)
	}
	if err != nil {
		return err
	}
	im, err := m.c.Images(ctx, kind, tmdbID)
	if err != nil && !IsNotFound(err) {
		return err
	}
	rating, err := m.fetchRating(ctx, kind, tmdbID)
	if err != nil {
		return err
	}
	// A collection that cannot be looked up now does not stop the match:
	// the movie is matched without one and its lookup is retried later
	// (retryPendingCollections, BackfillCollections).
	var coll sql.NullInt64
	collPending := false
	if kind == "movie" {
		var cerr error
		if coll, cerr = m.ensureCollection(ctx, d.Collection); cerr != nil {
			if !transient(ctx, cerr) {
				return cerr
			}
			collPending = true
			m.logger().Warn("looking up a movie's collection failed; retried later", "item", id, "err", cerr)
		}
	}
	if err := m.save(ctx, id, meta{
		title: d.Title, overview: d.Overview, year: d.Year, tmdbID: d.ID,
		rating: rating, setRating: true,
		collection: coll, setCollection: kind == "movie",
		originalLanguage: d.OriginalLanguage, setOriginalLanguage: true,
		images: map[string]string{
			"poster":   m.c.ImageURL(sizePoster, first(im.Poster(m.c.Language()), d.PosterPath)),
			"backdrop": m.c.ImageURL(sizeBackdrop, first(im.Backdrop(m.c.Language()), d.BackdropPath)),
			"logo":     m.c.ImageURL(sizeLogo, im.Logo(m.c.Language())),
		},
	}); err != nil {
		return err
	}
	if err := m.storeGenres(ctx, id, d.ID, d.Genres); err != nil {
		return err
	}
	if kind == "movie" {
		return m.setCollectionPending(ctx, id, collPending)
	}
	return nil
}

// seriesWithPendingChildren returns [itemID, tmdbID] of matched series
// with seasons or episodes that have no tmdb_id yet.
func (m *Matcher) seriesWithPendingChildren(ctx context.Context, force bool) ([][2]int64, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT s.id, s.tmdb_id FROM items s
		JOIN items z ON z.parent_id = s.id AND z.kind = 'season' AND z.season IS NOT NULL
		LEFT JOIN items a ON a.parent_id = z.id AND a.kind = 'episode'
		WHERE s.kind = 'series' AND s.tmdb_id IS NOT NULL AND (?1 OR z.status != 'unrecognized') AND (
			z.tmdb_id IS NULL OR
			(a.id IS NOT NULL AND a.tmdb_id IS NULL AND a.episode > 0 AND (?1 OR a.status != 'unrecognized')))
		ORDER BY s.id`, force)
	if err != nil {
		return nil, fmt.Errorf("look up series: %w", err)
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var p [2]int64
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type seasonRow struct {
	id      int64
	number  int
	matched bool
	status  string
}

// enrichChildren fills in seasons and episodes of series seriesID from
// TMDB series tvID. Returns the number of episodes filled in.
func (m *Matcher) enrichChildren(ctx context.Context, seriesID, tvID int64, force bool) (int, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, season, tmdb_id IS NOT NULL, status FROM items
		WHERE parent_id = ? AND kind = 'season' AND season IS NOT NULL ORDER BY season`, seriesID)
	if err != nil {
		return 0, fmt.Errorf("look up seasons: %w", err)
	}
	var seasons []seasonRow
	for rows.Next() {
		var s seasonRow
		if err := rows.Scan(&s.id, &s.number, &s.matched, &s.status); err != nil {
			rows.Close()
			return 0, err
		}
		seasons = append(seasons, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	done := 0
	var firstErr error
	for _, s := range seasons {
		if !force && s.status == "unrecognized" {
			continue
		}
		n, err := m.enrichSeason(ctx, tvID, s, force)
		done += n
		if err != nil {
			if fatal(err) {
				return done, err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return done, firstErr
}

func (m *Matcher) enrichSeason(ctx context.Context, tvID int64, s seasonRow, force bool) (int, error) {
	eps, err := m.pendingEpisodes(ctx, s.id, force)
	if err != nil {
		return 0, err
	}
	if s.matched && len(eps) == 0 {
		return 0, nil
	}
	sd, err := m.c.Season(ctx, tvID, s.number)
	if IsNotFound(err) {
		ids := []int64{s.id}
		for _, e := range eps {
			ids = append(ids, e.id)
		}
		for _, id := range ids {
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'unrecognized' WHERE id = ? AND status = 'ok'`, id); err != nil {
				return 0, fmt.Errorf("store status: %w", err)
			}
		}
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !s.matched {
		title := sd.Name
		if title == "" {
			title = fmt.Sprintf("Season %d", s.number)
		}
		if err := m.save(ctx, s.id, meta{
			title: title, overview: sd.Overview, year: yearOf(sd.AirDate), tmdbID: sd.ID,
			images: map[string]string{"poster": m.c.ImageURL(sizePoster, sd.PosterPath)},
		}); err != nil {
			return 0, err
		}
	}
	byNum := map[int]Episode{}
	for _, e := range sd.Episodes {
		byNum[e.Number] = e
	}
	done := 0
	for _, it := range eps {
		e, ok := byNum[it.number]
		if !ok {
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'unrecognized' WHERE id = ? AND status = 'ok'`, it.id); err != nil {
				return done, fmt.Errorf("store status: %w", err)
			}
			continue
		}
		title := e.Name
		if title == "" {
			title = it.title
		}
		if err := m.save(ctx, it.id, meta{
			title: title, overview: e.Overview, tmdbID: e.ID,
			images: map[string]string{"still": m.c.ImageURL(sizeStill, e.StillPath)},
		}); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

type episodeRow struct {
	id     int64
	number int
	title  string
}

// pendingEpisodes returns the episodes of season seasonID without tmdb_id.
func (m *Matcher) pendingEpisodes(ctx context.Context, seasonID int64, force bool) ([]episodeRow, error) {
	q := `SELECT id, episode, title FROM items
		WHERE parent_id = ? AND kind = 'episode' AND tmdb_id IS NULL AND episode > 0`
	if !force {
		q += ` AND status != 'unrecognized'`
	}
	rows, err := m.db.QueryContext(ctx, q+` ORDER BY episode`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("look up episodes: %w", err)
	}
	defer rows.Close()
	var out []episodeRow
	for rows.Next() {
		var e episodeRow
		if err := rows.Scan(&e.id, &e.number, &e.title); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// meta is what save stores on an item. images maps a column (poster,
// backdrop, logo, still) to an image URL ("" = empty).
type meta struct {
	title    string
	overview string
	year     int // 0 = keep
	tmdbID   int64
	images   map[string]string

	rating    *int // TMDB age rating (nil = unknown); stored only with setRating
	setRating bool // movies and series; seasons and episodes keep NULL (they inherit)

	collection    sql.NullInt64 // collections.id (NULL = none); stored only with setCollection
	setCollection bool          // movies

	originalLanguage    string // ISO 639-1 ("" = unknown); stored only with setOriginalLanguage
	setOriginalLanguage bool   // movies and series
}

var imageColumns = map[string]bool{"poster": true, "backdrop": true, "logo": true, "still": true}

// imageColumnList are the image columns in a fixed order.
var imageColumnList = []string{"poster", "backdrop", "logo", "still"}

// storedImage is an image column of an item: the stored image's key and
// the TMDB URL it was downloaded from ("" for images from before schema
// version 8; stills.Source for a still made from the video).
type storedImage struct{ key, src string }

// storedImages returns the image columns of the item matching where.
func (m *Matcher) storedImages(ctx context.Context, where string, args ...any) (map[string]storedImage, bool, error) {
	var v [8]string
	err := m.db.QueryRowContext(ctx, `SELECT poster, poster_src, backdrop, backdrop_src, logo, logo_src, still, still_src
		FROM items WHERE `+where, args...).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7])
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("look up item: %w", err)
	}
	out := map[string]storedImage{}
	for i, col := range imageColumnList {
		out[col] = storedImage{key: v[2*i], src: v[2*i+1]}
	}
	return out, true, nil
}

// save downloads the images and updates the item. Replaced old images are
// removed; on an error the item stays unchanged and new downloads are
// cleaned up.
func (m *Matcher) save(ctx context.Context, id int64, md meta) error {
	var oldTMDB sql.NullInt64
	if err := m.db.QueryRowContext(ctx, `SELECT tmdb_id FROM items WHERE id = ?`, id).Scan(&oldTMDB); err != nil {
		return fmt.Errorf("look up item: %w", err)
	}
	old, _, err := m.storedImages(ctx, `id = ?`, id)
	if err != nil {
		return err
	}
	sameTitle := oldTMDB.Valid && oldTMDB.Int64 == md.tmdbID
	// A match (also a manual one of the same title) downloads everything again.
	got, fetched, err := m.fetchImages(ctx, id, md.images, old, sameTitle, false)
	if err != nil {
		return err
	}

	q := `UPDATE items SET title = ?, sort_title = ?, overview = ?, tmdb_id = ?,
		year = COALESCE(?, year), status = CASE WHEN status = 'problem' THEN 'problem' ELSE 'ok' END`
	args := []any{md.title, SortTitle(md.title, m.c.Language()), md.overview, md.tmdbID, nullInt(md.year)}
	if md.setRating {
		q += ", rating = ?"
		args = append(args, nullRating(md.rating))
	}
	if md.setCollection {
		q += ", collection_id = ?"
		args = append(args, md.collection)
	}
	if md.setOriginalLanguage {
		q += ", original_language = ?"
		args = append(args, md.originalLanguage)
	}
	for _, col := range imageColumnList {
		if g, ok := got[col]; ok {
			q += ", " + col + " = ?, " + col + "_src = ?"
			args = append(args, g.key, g.src)
		}
	}
	args = append(args, id)
	if _, err := m.db.ExecContext(ctx, q+" WHERE id = ?", args...); err != nil {
		m.removeNew(got)
		return fmt.Errorf("store item: %w", err)
	}
	m.removeReplaced(old, got)
	if !sameTitle { // segments are looked up by the match
		if err := segments.ForgetItem(ctx, m.db, id); err != nil {
			return fmt.Errorf("reset segments: %w", err)
		}
	}
	if fetched {
		m.imagesChanged()
	}
	return nil
}

// fetchImages downloads images (column → URL) for item id and returns the
// new image per column ("" key = no image; a column is missing when it
// keeps its image) and whether anything was downloaded. With sameTitle the
// current image is kept when the new one is over the size limit (else the
// column gets none: another title's image does not fit), and with reuse
// too when its source (old) did not change. On an error the new
// downloads are removed.
func (m *Matcher) fetchImages(ctx context.Context, id int64, imgs map[string]string, old map[string]storedImage, sameTitle, reuse bool) (got map[string]storedImage, fetched bool, err error) {
	got = map[string]storedImage{}
	defer func() {
		if err != nil {
			m.removeNew(got)
		}
	}()
	for _, col := range imageColumnList {
		u, ok := imgs[col]
		if !ok {
			continue
		}
		if u == "" {
			if col == "still" && old[col].src == stills.Source {
				continue // TMDB has none: the still from the video stays
			}
			got[col] = storedImage{}
			continue
		}
		if o := old[col]; reuse && sameTitle && o.key != "" && o.src == u {
			continue // unchanged
		}
		k, err := m.img.Fetch(ctx, u)
		if errors.Is(err, images.ErrTooLarge) {
			// Better no new image than no metadata at all.
			m.logger().Warn("image too large, skipped", "item", id, "kind", col, "url", u, "keptExisting", sameTitle)
			if !sameTitle {
				got[col] = storedImage{}
			}
			continue
		}
		if err != nil {
			return got, false, err
		}
		got[col] = storedImage{key: k, src: u}
		fetched = true
	}
	for col := range imgs {
		if !imageColumns[col] {
			return got, false, fmt.Errorf("unknown image column %q", col)
		}
	}
	return got, fetched, nil
}

// removeNew removes the images fetchImages downloaded.
func (m *Matcher) removeNew(got map[string]storedImage) {
	for _, g := range got {
		if g.key != "" {
			m.img.Remove(g.key)
		}
	}
}

// removeReplaced removes the old images that got replaced.
func (m *Matcher) removeReplaced(old, got map[string]storedImage) {
	for col, g := range got {
		if o := old[col].key; o != "" && o != g.key {
			m.img.Remove(o)
		}
	}
}

func (m *Matcher) logger() *slog.Logger {
	m.hookMu.Lock()
	defer m.hookMu.Unlock()
	return m.log
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
