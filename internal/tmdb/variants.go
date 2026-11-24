package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// settingVariantBackfill holds the progress of BackfillImageVariants: the
// last item id done, or "done".
const settingVariantBackfill = "image_variants_backfill"

const variantBatch = 100

// BackfillImageVariants makes the resized WebP versions of images that
// were downloaded before they existed. It runs once: it saves its resume
// point after every batch of items and marks itself done at the end, after
// which it does nothing (new downloads get their versions right away). It
// works one image at a time with a short pause, and the encoder runs at
// the lowest priority, so it can run in the background next to scans.
// It returns how many images it resized. Without a resizer with WebP
// support it returns an error and is not marked done.
func (m *Matcher) BackfillImageVariants(ctx context.Context) (int, error) {
	var state string
	err := m.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingVariantBackfill).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read backfill state: %w", err)
	}
	if state == "done" {
		return 0, nil
	}
	if m.img.Resizer == nil {
		return 0, errors.New("no image resizer")
	}
	if err := m.img.Resizer.Available(ctx); err != nil {
		return 0, err
	}
	after, _ := strconv.ParseInt(state, 10, 64)
	made := 0
	for {
		ids, imgs, err := m.variantBatch(ctx, after)
		if err != nil {
			return made, err
		}
		if len(ids) == 0 {
			return made, m.saveVariantState(ctx, "done")
		}
		for i, row := range imgs {
			for kind, key := range row {
				if key == "" || m.img.HasVariants(key, kind) {
					continue
				}
				if _, ok := m.img.Path(key); !ok {
					continue
				}
				if err := m.img.MakeVariants(ctx, key, kind); err != nil {
					if ctx.Err() != nil {
						return made, ctx.Err()
					}
					if m.img.Log != nil {
						m.img.Log.Warn("resizing image failed; the original is served instead",
							"item", ids[i], "kind", kind, "key", key, "err", err)
					}
				} else {
					made++
				}
				if m.variantPause > 0 {
					select {
					case <-ctx.Done():
						return made, ctx.Err()
					case <-time.After(m.variantPause):
					}
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return made, err
		}
		after = ids[len(ids)-1]
		if err := m.saveVariantState(ctx, strconv.FormatInt(after, 10)); err != nil {
			return made, err
		}
	}
}

// variantBatch returns the next items after id with images: their ids
// and per item a map of kind → key.
func (m *Matcher) variantBatch(ctx context.Context, after int64) ([]int64, []map[string]string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, poster, backdrop, logo, still FROM items
		WHERE id > ? AND (poster != '' OR backdrop != '' OR logo != '' OR still != '')
		ORDER BY id LIMIT ?`, after, variantBatch)
	if err != nil {
		return nil, nil, fmt.Errorf("look up images: %w", err)
	}
	defer rows.Close()
	var ids []int64
	var imgs []map[string]string
	for rows.Next() {
		var id int64
		var p, b, l, s string
		if err := rows.Scan(&id, &p, &b, &l, &s); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		imgs = append(imgs, map[string]string{"poster": p, "backdrop": b, "logo": l, "still": s})
	}
	return ids, imgs, rows.Err()
}

func (m *Matcher) saveVariantState(ctx context.Context, v string) error {
	if _, err := m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingVariantBackfill, v); err != nil {
		return fmt.Errorf("save backfill state: %w", err)
	}
	return nil
}
