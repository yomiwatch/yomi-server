package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/yomiwatch/yomi-server/internal/images"
)

const variantBatch = 100

// VariantWorker makes the resized WebP versions of images (images.Widths)
// in the background, apart from matching: one sweep after the startup
// delay and one after every Nudge. A sweep goes over all items with
// images and resizes the ones whose versions are missing (cheap checks
// for the rest), one image at a time with a short pause; the encoder runs
// at the lowest priority. Without WebP support a sweep does nothing (logged
// once). An image that fails is not tried again until the next start.
// Until an image has its versions, the original is served.
type VariantWorker struct {
	db    *sql.DB
	img   *images.Store
	log   *slog.Logger
	nudge chan struct{}
	pause time.Duration // after each resized image

	// Only used by the goroutine that sweeps.
	failed       map[string]bool
	warnedNoWebP bool
	webpOK       bool // Available succeeded once: it stays so for this process
}

// NewVariantWorker creates a VariantWorker for the images of the items in db.
func NewVariantWorker(db *sql.DB, img *images.Store, log *slog.Logger) *VariantWorker {
	return &VariantWorker{db: db, img: img, log: log, nudge: make(chan struct{}, 1),
		pause: 50 * time.Millisecond, failed: map[string]bool{}}
}

// Nudge asks for a sweep (soon after the current one, if one is running).
// It never blocks.
func (w *VariantWorker) Nudge() {
	select {
	case w.nudge <- struct{}{}:
	default:
	}
}

// Run sweeps after delay and then after every Nudge, until ctx is done.
func (w *VariantWorker) Run(ctx context.Context, delay time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	for {
		select { // this sweep covers nudges from before it
		case <-w.nudge:
		default:
		}
		if n := w.Sweep(ctx); n > 0 {
			w.log.Info("resized versions of images made", "images", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.nudge:
		}
	}
}

// Sweep resizes the images of all items whose versions are missing and
// returns how many images it did.
func (w *VariantWorker) Sweep(ctx context.Context) int {
	if w.img.Resizer == nil {
		return 0
	}
	if !w.webpOK {
		if err := w.img.Resizer.Available(ctx); err != nil {
			if !w.warnedNoWebP && ctx.Err() == nil {
				w.warnedNoWebP = true
				w.log.Info("no resized images: ffmpeg has no libwebp encoder; the originals are served", "err", err)
			}
			return 0
		}
		w.webpOK = true
	}
	made := 0
	var after int64
	for {
		ids, imgs, err := w.batch(ctx, after)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Warn("looking up images to resize failed", "err", err)
			}
			return made
		}
		if len(ids) == 0 {
			return made
		}
		for i, row := range imgs {
			for _, kind := range []string{"poster", "backdrop", "logo", "still"} {
				key := row[kind]
				if key == "" || w.failed[key] || w.img.HasVariants(key, kind) {
					continue
				}
				if _, ok := w.img.Path(key); !ok {
					continue
				}
				if err := w.img.MakeVariants(ctx, key, kind); err != nil {
					if ctx.Err() != nil {
						return made
					}
					if errors.Is(err, images.ErrRemoved) {
						continue // replaced meanwhile; its successor gets a turn
					}
					w.failed[key] = true
					w.log.Warn("resizing image failed; the original is served instead",
						"item", ids[i], "kind", kind, "key", key, "err", err)
				} else {
					made++
				}
				if w.pause > 0 {
					select {
					case <-ctx.Done():
						return made
					case <-time.After(w.pause):
					}
				}
			}
		}
		after = ids[len(ids)-1]
	}
}

// batch returns the next items after id with images: their ids and per
// item a map of kind → key.
func (w *VariantWorker) batch(ctx context.Context, after int64) ([]int64, []map[string]string, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT id, poster, backdrop, logo, still FROM items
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
