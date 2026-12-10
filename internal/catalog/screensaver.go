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
	return items, nil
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
