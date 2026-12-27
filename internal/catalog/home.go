package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
)

// CollectionImages are the image URLs of a collection ("" when none).
type CollectionImages struct {
	Poster        string `json:"poster"`
	Backdrop      string `json:"backdrop"`
	BackdropFocus *Focus `json:"backdropFocus,omitempty"`
}

// CollectionCard is a TMDB collection on the home screen. Count is the
// number of its movies the profile may see.
type CollectionCard struct {
	ID     int64            `json:"id"`
	Name   string           `json:"name"`
	Images CollectionImages `json:"images"`
	Count  int              `json:"count"`
}

// Collection is a collection's page: its movies the profile may see.
type Collection struct {
	ID       int64            `json:"id"`
	Name     string           `json:"name"`
	Overview string           `json:"overview"`
	Images   CollectionImages `json:"images"`
	Items    []Item           `json:"items"`
}

// newEpisodeCandidates caps the series newEpisodes examines per request.
const newEpisodeCandidates = 4 * rowLimit

// newEpisodes: the series whose next episode (nextEpisode, as continue
// watching picks it) the profile has not started and was added after its
// last activity in the series (its newest progress update): a viewer who
// is caught up gets a new episode. Card: that episode; newest addition
// first. A series with an episode in progress, or whose viewer is behind,
// stays in continue watching.
func (c *Catalog) newEpisodes(ctx context.Context, profileID int64) ([]Item, error) {
	// Candidates: series with an unwatched playable episode added after the
	// last activity, newest such addition first, at most
	// newEpisodeCandidates (each costs a load of its episodes).
	rows, err := c.rd.QueryContext(ctx, `WITH act AS (
			SELECT z.parent_id AS sid, MAX(p.updated_at) AS last FROM progress p
			JOIN items e ON e.id = p.item_id AND e.kind = 'episode'
			JOIN items z ON z.id = e.parent_id
			WHERE p.profile_id = @pid AND z.parent_id IS NOT NULL
			GROUP BY z.parent_id)
		SELECT act.sid, act.last FROM act
		JOIN items z ON z.parent_id = act.sid AND z.kind = 'season'
		JOIN items e ON e.parent_id = z.id
		WHERE +e.kind = 'episode' AND e.added_at > act.last
			AND NOT EXISTS (SELECT 1 FROM progress pw WHERE pw.item_id = e.id AND pw.profile_id = @pid AND pw.watched = 1)
			AND `+playableEp+`
		GROUP BY act.sid ORDER BY MAX(e.added_at) DESC, act.sid DESC LIMIT @cap`,
		sql.Named("pid", profileID), sql.Named("cap", newEpisodeCandidates))
	if err != nil {
		return nil, fmt.Errorf("series with new episodes: %w", err)
	}
	type seriesLast struct{ id, last int64 }
	var series []seriesLast
	for rows.Next() {
		var sl seriesLast
		if err := rows.Scan(&sl.id, &sl.last); err != nil {
			rows.Close()
			return nil, err
		}
		series = append(series, sl)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Item{}
	for _, sl := range series {
		if len(out) == rowLimit {
			break
		}
		if c.onNewEpisodeCandidate != nil {
			c.onNewEpisodeCandidate()
		}
		eps, err := c.seriesEpisodes(ctx, profileID, sl.id)
		if err != nil {
			return nil, err
		}
		if next := nextEpisode(eps); next != nil && next.Progress == nil && next.AddedAt > sl.last {
			out = append(out, *next)
		}
	}
	slices.SortStableFunc(out, func(a, b Item) int {
		return cmp.Or(cmp.Compare(b.AddedAt, a.AddedAt), cmp.Compare(b.SeriesID, a.SeriesID))
	})
	return out, nil
}

// collectionCards: the collections with at least two movies the profile may
// see, the one with the most recently added such movie first.
func (c *Catalog) collectionCards(ctx context.Context, profileID int64) ([]CollectionCard, error) {
	rows, err := c.rd.QueryContext(ctx, `SELECT col.id, col.name, col.poster, col.backdrop, COUNT(*), bf.x, bf.y FROM collections col
		JOIN items i ON i.collection_id = col.id
		LEFT JOIN image_focus bf ON bf.key = col.backdrop
		WHERE i.kind = 'movie' AND `+visibleCond+`
		GROUP BY col.id HAVING COUNT(*) >= 2
		ORDER BY MAX(i.added_at) DESC, col.id DESC LIMIT @lim`,
		sql.Named("pid", profileID), sql.Named("lim", rowLimit))
	if err != nil {
		return nil, fmt.Errorf("query collections: %w", err)
	}
	defer rows.Close()
	out := []CollectionCard{}
	for rows.Next() {
		var cc CollectionCard
		var poster, backdrop string
		var fx, fy sql.NullFloat64
		if err := rows.Scan(&cc.ID, &cc.Name, &poster, &backdrop, &cc.Count, &fx, &fy); err != nil {
			return nil, fmt.Errorf("read collection: %w", err)
		}
		cc.Images = CollectionImages{Poster: c.url(poster), Backdrop: c.url(backdrop)}
		if backdrop != "" {
			cc.Images.BackdropFocus = focusOf(fx, fy)
		}
		out = append(out, cc)
	}
	return out, rows.Err()
}

// Collection returns a collection's page: its movies the profile may see,
// by year (unknown last), then title. ErrNotFound for an unknown collection
// and for one without such movies.
func (c *Catalog) Collection(ctx context.Context, profileID, id int64) (Collection, error) {
	items, err := c.query(ctx, profileID, `WHERE i.kind = 'movie' AND i.collection_id = ? AND `+visibleCond+`
		ORDER BY COALESCE(i.year, 0) = 0, i.year, i.sort_title, i.id`, id)
	if err != nil {
		return Collection{}, err
	}
	if len(items) == 0 {
		return Collection{}, ErrNotFound
	}
	col := Collection{ID: id, Items: items}
	var poster, backdrop string
	var fx, fy sql.NullFloat64
	err = c.rd.QueryRowContext(ctx, `SELECT col.name, col.overview, col.poster, col.backdrop, bf.x, bf.y FROM collections col
		LEFT JOIN image_focus bf ON bf.key = col.backdrop WHERE col.id = ?`, id).
		Scan(&col.Name, &col.Overview, &poster, &backdrop, &fx, &fy)
	if errors.Is(err, sql.ErrNoRows) {
		return Collection{}, ErrNotFound
	}
	if err != nil {
		return Collection{}, fmt.Errorf("look up collection: %w", err)
	}
	col.Images = CollectionImages{Poster: c.url(poster), Backdrop: c.url(backdrop)}
	if backdrop != "" {
		col.Images.BackdropFocus = focusOf(fx, fy)
	}
	return col, nil
}

// discover: up to rowLimit movies and series the profile may see and has
// not started (no progress on the movie or on any episode of the series),
// in an order that is random but fixed per profile and day (the clock's
// date in its own time zone).
func (c *Catalog) discover(ctx context.Context, profileID int64) ([]Item, error) {
	rows, err := c.rd.QueryContext(ctx, `SELECT i.id FROM items i
		WHERE i.kind IN ('movie', 'series') AND `+visibleCond+` AND NOT (CASE WHEN i.kind = 'movie'
			THEN EXISTS (SELECT 1 FROM progress pd WHERE pd.item_id = i.id AND pd.profile_id = @pid)
			ELSE EXISTS (SELECT 1 FROM items z2 JOIN items e2 ON e2.parent_id = z2.id
				JOIN progress pd ON pd.item_id = e2.id AND pd.profile_id = @pid WHERE z2.parent_id = i.id) END)`,
		sql.Named("pid", profileID))
	if err != nil {
		return nil, fmt.Errorf("query discover: %w", err)
	}
	type scored struct {
		id    int64
		score uint64
	}
	var cands []scored
	day := c.now().Format("2006-01-02")
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		h := fnv.New64a()
		fmt.Fprintf(h, "%d|%s|%d", profileID, day, id)
		cands = append(cands, scored{id, h.Sum64()})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(cands, func(a, b scored) int { return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(a.id, b.id)) })
	cands = cands[:min(len(cands), rowLimit)]
	if len(cands) == 0 {
		return []Item{}, nil
	}
	args := make([]any, len(cands))
	pos := map[int64]int{}
	for i, s := range cands {
		args[i] = s.id
		pos[s.id] = i
	}
	items, err := c.query(ctx, profileID, `WHERE i.id IN (?`+strings.Repeat(`,?`, len(cands)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, func(a, b Item) int { return cmp.Compare(pos[a.ID], pos[b.ID]) })
	return items, nil
}
