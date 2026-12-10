package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The TV screensaver shows up to screensaverMax titles: screensaverNew
// new ones (not started, added in the last screensaverNewDays days),
// screensaverFresh other not started ones and screensaverKnown started
// ones. A short pool is filled from the others, new first.
const (
	screensaverMax     = 20
	screensaverNew     = 6
	screensaverFresh   = 12
	screensaverKnown   = 2
	screensaverNewDays = 30
)

// Screensaver picks the titles (movies and series with a backdrop, visible
// to the profile) for the TV screensaver, in a random order per call.
func (c *Catalog) Screensaver(ctx context.Context, profileID int64) ([]Item, error) {
	newer, fresh, known, err := c.screensaverPools(ctx, profileID)
	if err != nil {
		return nil, err
	}

	var picked []int64
	for _, p := range [][]int64{newer, fresh, known} {
		c.shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
	}
	var rest [][]int64
	for _, q := range []struct {
		pool  []int64
		quota int
	}{{newer, screensaverNew}, {fresh, screensaverFresh}, {known, screensaverKnown}} {
		n := min(q.quota, len(q.pool))
		picked = append(picked, q.pool[:n]...)
		rest = append(rest, q.pool[n:])
	}
	for _, r := range rest {
		picked = append(picked, r[:min(len(r), screensaverMax-len(picked))]...)
	}
	if len(picked) == 0 {
		return []Item{}, nil
	}
	c.shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })

	args := make([]any, len(picked))
	pos := map[int64]int{}
	for i, id := range picked {
		args[i] = id
		pos[id] = i
	}
	items, err := c.query(ctx, profileID, `WHERE i.id IN (?`+strings.Repeat(`,?`, len(picked)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, func(a, b Item) int { return pos[a.ID] - pos[b.ID] })
	genres, err := c.genresOf(ctx, picked)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Genres = genres[items[i].ID]
	}
	return items, nil
}

// genresOf returns the genre names of the movies and series ids, in
// TMDB's order; an item without genres is missing.
func (c *Catalog) genresOf(ctx context.Context, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := c.rd.QueryContext(ctx, `SELECT ig.item_id, g.name FROM item_genres ig JOIN genres g ON g.id = ig.genre_id
		WHERE ig.item_id IN (?`+strings.Repeat(`,?`, len(ids)-1)+`) AND g.name != '' ORDER BY ig.item_id, ig.position`, args...)
	if err != nil {
		return nil, fmt.Errorf("query genres: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

// screensaverPools sorts the candidate titles into new (not started, added
// in the last screensaverNewDays days; a series by its newest episode),
// fresh (other not started) and known (started) ones.
func (c *Catalog) screensaverPools(ctx context.Context, profileID int64) (newer, fresh, known []int64, err error) {
	rows, err := c.rd.QueryContext(ctx, `SELECT i.id, `+SortAdded+`, CASE WHEN i.kind = 'movie'
			THEN EXISTS (SELECT 1 FROM progress pd WHERE pd.item_id = i.id AND pd.profile_id = @pid)
			ELSE EXISTS (SELECT 1 FROM items z2 JOIN items e2 ON e2.parent_id = z2.id
				JOIN progress pd ON pd.item_id = e2.id AND pd.profile_id = @pid WHERE z2.parent_id = i.id) END
		FROM items i WHERE i.kind IN ('movie', 'series') AND `+visibleCond+` AND i.backdrop != ''`,
		sql.Named("pid", profileID))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query screensaver: %w", err)
	}
	defer rows.Close()
	cutoff := c.now().Add(-screensaverNewDays * 24 * time.Hour).Unix()
	for rows.Next() {
		var id, added int64
		var started bool
		if err := rows.Scan(&id, &added, &started); err != nil {
			return nil, nil, nil, err
		}
		switch {
		case started:
			known = append(known, id)
		case added >= cutoff:
			newer = append(newer, id)
		default:
			fresh = append(fresh, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return newer, fresh, known, nil
}
