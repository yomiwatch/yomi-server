package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/flowan/yomi-server/internal/images"
)

// Afbeeldingsgroottes zoals ze worden opgeslagen.
const (
	sizePoster   = "w780"
	sizeBackdrop = "original"
	sizeLogo     = "w500"
	sizeStill    = "w780"
)

// EnrichResult telt wat een verrijkingsronde heeft gedaan.
type EnrichResult struct {
	Matched  int // films en series gekoppeld
	NotFound int // films en series niet herkend
	Failed   int // films en series (of hun seizoenen) mislukt door een fout; volgende ronde opnieuw
	Episodes int // afleveringen aangevuld
}

// Matcher koppelt items aan TMDB en slaat metadata en afbeeldingen op.
type Matcher struct {
	db  *sql.DB
	c   *Client
	img *images.Store
	mu  sync.Mutex
}

// NewMatcher maakt een Matcher.
func NewMatcher(db *sql.DB, c *Client, img *images.Store) *Matcher {
	return &Matcher{db: db, c: c, img: img}
}

var errNotFound = errors.New("niet gevonden op TMDB")

// fatal meldt fouten waarbij doorgaan met andere items geen zin heeft.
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

// EnrichPending koppelt films en series zonder tmdb_id (status 'ok', met
// force ook 'niet_herkend'; 'probleem' nooit) en vult seizoenen en
// afleveringen van gekoppelde series aan.
func (m *Matcher) EnrichPending(ctx context.Context, force bool) (EnrichResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res EnrichResult
	if !m.c.HasKey() {
		return res, ErrNoKey
	}
	statuses := "('ok')"
	if force {
		statuses = "('ok', 'niet_herkend')"
	}
	items, err := m.pendingItems(ctx, `SELECT id, kind, title, COALESCE(year, 0) FROM items
		WHERE kind IN ('film', 'serie') AND tmdb_id IS NULL AND status IN `+statuses+` ORDER BY id`)
	if err != nil {
		return res, err
	}
	for _, it := range items {
		err := m.matchItem(ctx, it)
		switch {
		case err == nil:
			res.Matched++
		case errors.Is(err, errNotFound):
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'niet_herkend' WHERE id = ? AND status != 'probleem'`, it.id); err != nil {
				return res, fmt.Errorf("status opslaan: %w", err)
			}
			res.NotFound++
		case fatal(err):
			return res, err
		default:
			res.Failed++
		}
	}

	series, err := m.seriesWithPendingChildren(ctx, force)
	if err != nil {
		return res, err
	}
	for _, s := range series {
		n, err := m.enrichChildren(ctx, s[0], s[1], force)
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

// Assign koppelt een film of serie handmatig aan tmdbID, haalt alle
// metadata en afbeeldingen opnieuw op en zet de status op 'ok' (een
// 'probleem' met bestanden blijft staan).
func (m *Matcher) Assign(ctx context.Context, itemID, tmdbID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var kind string
	err := m.db.QueryRowContext(ctx, `SELECT kind FROM items WHERE id = ?`, itemID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("item niet gevonden")
	}
	if err != nil {
		return fmt.Errorf("item opzoeken: %w", err)
	}
	switch kind {
	case "film":
		return m.applyDetails(ctx, itemID, "movie", tmdbID)
	case "serie":
		if err := m.applyDetails(ctx, itemID, "tv", tmdbID); err != nil {
			return err
		}
		// Seizoenen en afleveringen horen nu bij een andere serie: opnieuw aanvullen.
		if _, err := m.db.ExecContext(ctx, `UPDATE items SET tmdb_id = NULL,
			status = CASE WHEN status = 'niet_herkend' THEN 'ok' ELSE status END
			WHERE (kind = 'seizoen' AND parent_id = ? AND season IS NOT NULL)
			   OR (kind = 'aflevering' AND episode > 0 AND parent_id IN (SELECT id FROM items WHERE parent_id = ? AND kind = 'seizoen'))`,
			itemID, itemID); err != nil {
			return fmt.Errorf("afleveringen terugzetten: %w", err)
		}
		_, err := m.enrichChildren(ctx, itemID, tmdbID, true)
		return err
	default:
		return fmt.Errorf("alleen films en series kunnen worden gekoppeld")
	}
}

func (m *Matcher) pendingItems(ctx context.Context, q string, args ...any) ([]pending, error) {
	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("items opzoeken: %w", err)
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

// matchItem zoekt een film of serie op en slaat de beste treffer op.
func (m *Matcher) matchItem(ctx context.Context, it pending) error {
	search, kind := m.c.SearchMovie, "movie"
	if it.kind == "serie" {
		search, kind = m.c.SearchTV, "tv"
	}
	results, err := search(ctx, it.title, it.year)
	if err == nil && len(results) == 0 && it.year > 0 {
		// Het jaar in de bestandsnaam klopt soms niet: probeer zonder.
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

// applyDetails haalt details en afbeeldingen van een film of serie op en
// slaat ze op bij item id.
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
	return m.save(ctx, id, meta{
		title: d.Title, overview: d.Overview, year: d.Year, tmdbID: d.ID,
		images: map[string]string{
			"poster":   m.c.ImageURL(sizePoster, d.PosterPath),
			"backdrop": m.c.ImageURL(sizeBackdrop, d.BackdropPath),
			"logo":     m.c.ImageURL(sizeLogo, im.Logo()),
		},
	})
}

// seriesWithPendingChildren geeft [itemID, tmdbID] van gekoppelde series
// met seizoenen of afleveringen die nog geen tmdb_id hebben.
func (m *Matcher) seriesWithPendingChildren(ctx context.Context, force bool) ([][2]int64, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT s.id, s.tmdb_id FROM items s
		JOIN items z ON z.parent_id = s.id AND z.kind = 'seizoen' AND z.season IS NOT NULL
		LEFT JOIN items a ON a.parent_id = z.id AND a.kind = 'aflevering'
		WHERE s.kind = 'serie' AND s.tmdb_id IS NOT NULL AND (?1 OR z.status != 'niet_herkend') AND (
			z.tmdb_id IS NULL OR
			(a.id IS NOT NULL AND a.tmdb_id IS NULL AND a.episode > 0 AND (?1 OR a.status != 'niet_herkend')))
		ORDER BY s.id`, force)
	if err != nil {
		return nil, fmt.Errorf("series opzoeken: %w", err)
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

// enrichChildren vult seizoenen en afleveringen van serie serieID aan met
// TMDB-serie tvID. Geeft het aantal aangevulde afleveringen terug.
func (m *Matcher) enrichChildren(ctx context.Context, serieID, tvID int64, force bool) (int, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, season, tmdb_id IS NOT NULL, status FROM items
		WHERE parent_id = ? AND kind = 'seizoen' AND season IS NOT NULL ORDER BY season`, serieID)
	if err != nil {
		return 0, fmt.Errorf("seizoenen opzoeken: %w", err)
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
		if !force && s.status == "niet_herkend" {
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
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'niet_herkend' WHERE id = ? AND status = 'ok'`, id); err != nil {
				return 0, fmt.Errorf("status opslaan: %w", err)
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
			title = fmt.Sprintf("Seizoen %d", s.number)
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
			if _, err := m.db.ExecContext(ctx, `UPDATE items SET status = 'niet_herkend' WHERE id = ? AND status = 'ok'`, it.id); err != nil {
				return done, fmt.Errorf("status opslaan: %w", err)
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

// pendingEpisodes geeft de afleveringen van seizoen seasonID zonder tmdb_id.
func (m *Matcher) pendingEpisodes(ctx context.Context, seasonID int64, force bool) ([]episodeRow, error) {
	q := `SELECT id, episode, title FROM items
		WHERE parent_id = ? AND kind = 'aflevering' AND tmdb_id IS NULL AND episode > 0`
	if !force {
		q += ` AND status != 'niet_herkend'`
	}
	rows, err := m.db.QueryContext(ctx, q+` ORDER BY episode`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("afleveringen opzoeken: %w", err)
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

// meta is wat save bij een item opslaat. images koppelt een kolom
// (poster, backdrop, logo, still) aan een afbeeldings-URL ("" = leeg).
type meta struct {
	title    string
	overview string
	year     int // 0 = laten staan
	tmdbID   int64
	images   map[string]string
}

var imageColumns = map[string]bool{"poster": true, "backdrop": true, "logo": true, "still": true}

// save downloadt de afbeeldingen en werkt het item bij. Oude afbeeldingen
// die zijn vervangen worden verwijderd; bij een fout blijft het item
// ongewijzigd en worden nieuwe downloads opgeruimd.
func (m *Matcher) save(ctx context.Context, id int64, md meta) (err error) {
	keys := map[string]string{}
	defer func() {
		if err != nil {
			for _, k := range keys {
				m.img.Remove(k)
			}
		}
	}()
	for col, u := range md.images {
		if !imageColumns[col] {
			return fmt.Errorf("onbekende afbeeldingskolom %q", col)
		}
		if u == "" {
			keys[col] = ""
			continue
		}
		k, err := m.img.Fetch(ctx, u)
		if err != nil {
			return err
		}
		keys[col] = k
	}

	var old [4]string
	if err := m.db.QueryRowContext(ctx, `SELECT poster, backdrop, logo, still FROM items WHERE id = ?`, id).
		Scan(&old[0], &old[1], &old[2], &old[3]); err != nil {
		return fmt.Errorf("item opzoeken: %w", err)
	}
	oldByCol := map[string]string{"poster": old[0], "backdrop": old[1], "logo": old[2], "still": old[3]}

	q := `UPDATE items SET title = ?, sort_title = ?, overview = ?, tmdb_id = ?,
		year = COALESCE(?, year), status = CASE WHEN status = 'probleem' THEN 'probleem' ELSE 'ok' END`
	args := []any{md.title, SortTitle(md.title), md.overview, md.tmdbID, nullInt(md.year)}
	for _, col := range []string{"poster", "backdrop", "logo", "still"} {
		if k, ok := keys[col]; ok {
			q += ", " + col + " = ?"
			args = append(args, k)
		}
	}
	args = append(args, id)
	if _, err := m.db.ExecContext(ctx, q+" WHERE id = ?", args...); err != nil {
		return fmt.Errorf("item opslaan: %w", err)
	}
	for col, k := range keys {
		if o := oldByCol[col]; o != "" && o != k {
			m.img.Remove(o)
		}
	}
	return nil
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
