package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/proccost"
)

const variantBatch = 100

// VariantWorker makes the resized WebP versions of images (images.Widths)
// and finds the focus of backdrops (images.Focus) in the background, apart
// from matching: one sweep after the startup delay and one after every
// Nudge. A sweep goes over all items with images and does the ones whose
// versions or focus are missing (cheap checks for the rest), one image at a
// time with a short pause; ffmpeg runs at the lowest priority. Without WebP
// support no versions are made (logged once). An image that fails is not
// tried again until the next start. Until an image has its versions, the
// original is served; until a backdrop has its focus, the clients crop it
// as before.
type VariantWorker struct {
	db    *sql.DB
	img   *images.Store
	log   *slog.Logger
	nudge chan struct{}
	pause time.Duration // after each resized image

	// Only used by the goroutine that sweeps.
	failed       map[string]bool
	focusFailed  map[string]bool
	warnedNoWebP bool
	webpOK       bool // Available succeeded once: it stays so for this process
}

// NewVariantWorker creates a VariantWorker for the images of the items in db.
func NewVariantWorker(db *sql.DB, img *images.Store, log *slog.Logger) *VariantWorker {
	return &VariantWorker{db: db, img: img, log: log, nudge: make(chan struct{}, 1),
		pause: 50 * time.Millisecond, failed: map[string]bool{}, focusFailed: map[string]bool{}}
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
		sctx, meter := proccost.Start(ctx)
		if n := w.Sweep(sctx); n > 0 {
			w.log.Info("resized versions and focus of images made", append([]any{"images", n}, meter.Total().Attrs()...)...)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.nudge:
		}
	}
}

// Sweep resizes the images of all items and collections whose versions are
// missing and finds the focus of their backdrops that have none; it returns
// how many images it did.
func (w *VariantWorker) Sweep(ctx context.Context) int {
	resize := w.img.Resizer != nil
	if resize && !w.webpOK {
		if err := w.img.Resizer.Available(ctx); err != nil {
			if !w.warnedNoWebP && ctx.Err() == nil {
				w.warnedNoWebP = true
				w.log.Info("no resized images: ffmpeg has no libwebp encoder; the originals are served", "err", err)
			}
			resize = false
		} else {
			w.webpOK = true
		}
	}
	var focused map[string]bool
	if w.img.Focuser != nil {
		var err error
		if focused, err = w.focusedKeys(ctx); err != nil {
			if ctx.Err() == nil {
				w.log.Warn("looking up the focus of images failed", "err", err)
			}
			return 0
		}
	}
	if !resize && focused == nil {
		return 0
	}
	made := 0
	for _, src := range imageSources {
		n, done := w.sweep(ctx, src, resize, focused)
		made += n
		if done {
			return made
		}
	}
	return made
}

// focusedKeys are the image keys with a focus; the focus of keys no item
// or collection uses any more is removed first.
func (w *VariantWorker) focusedKeys(ctx context.Context) (map[string]bool, error) {
	if _, err := w.db.ExecContext(ctx, `DELETE FROM image_focus WHERE key NOT IN
		(SELECT backdrop FROM items WHERE backdrop != '' UNION SELECT backdrop FROM collections WHERE backdrop != '')`); err != nil {
		return nil, fmt.Errorf("remove unused focus: %w", err)
	}
	rows, err := w.db.QueryContext(ctx, `SELECT key FROM image_focus`)
	if err != nil {
		return nil, fmt.Errorf("look up focus: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// focus finds and stores the focus of backdrop key (no face: stored
// without a point, so it is not looked at again); done is false when there
// was nothing to do.
func (w *VariantWorker) focus(ctx context.Context, key string) (done bool, err error) {
	src, ok := w.img.Path(key)
	if !ok || strings.EqualFold(filepath.Ext(src), ".svg") {
		return false, nil
	}
	f, ok, err := w.img.Focuser.Focus(ctx, src)
	if err != nil {
		return false, err
	}
	var x, y any // NULL: no face, cropped as before
	if ok {
		x, y = f.X, f.Y
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO image_focus(key, x, y) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET x = excluded.x, y = excluded.y`, key, x, y); err != nil {
		return false, fmt.Errorf("store focus: %w", err)
	}
	return true, nil
}

// imageSource is a table with images: the query for a batch after an id
// (one ? for the id, one for the limit; columns id, poster, backdrop,
// logo, still) and what its ids are called in the log.
type imageSource struct{ query, label string }

var imageSources = []imageSource{
	{`SELECT id, poster, backdrop, logo, still FROM items
		WHERE id > ? AND (poster != '' OR backdrop != '' OR logo != '' OR still != '')
		ORDER BY id LIMIT ?`, "item"},
	{`SELECT id, poster, backdrop, '', '' FROM collections
		WHERE id > ? AND (poster != '' OR backdrop != '')
		ORDER BY id LIMIT ?`, "collection"},
}

// sweep resizes the missing versions of the images of src; stop is true
// when the sweep must end (ctx done or a lookup failed).
func (w *VariantWorker) sweep(ctx context.Context, src imageSource, resize bool, focused map[string]bool) (made int, stop bool) {
	var after int64
	for {
		ids, imgs, err := w.batch(ctx, src.query, after)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Warn("looking up images to resize failed", "err", err)
			}
			return made, true
		}
		if len(ids) == 0 {
			return made, false
		}
		for i, row := range imgs {
			if key := row["backdrop"]; focused != nil && key != "" && !focused[key] && !w.focusFailed[key] {
				did, err := w.focus(ctx, key)
				if ctx.Err() != nil {
					return made, true
				}
				if err != nil {
					w.focusFailed[key] = true
					w.log.Warn("finding the focus of a backdrop failed; it is cropped as before",
						src.label, ids[i], "key", key, "err", err)
				}
				focused[key] = true // once per sweep, also when there was nothing to do
				if did && !w.pauseDone(ctx) {
					return made, true
				}
				if did {
					made++
				}
			}
			for _, kind := range []string{"poster", "backdrop", "logo", "still"} {
				key := row[kind]
				if !resize || key == "" || w.failed[key] || w.img.HasVariants(key, kind) {
					continue
				}
				if _, ok := w.img.Path(key); !ok {
					continue
				}
				if err := w.img.MakeVariants(ctx, key, kind); err != nil {
					if ctx.Err() != nil {
						return made, true
					}
					if errors.Is(err, images.ErrRemoved) {
						continue // replaced meanwhile; its successor gets a turn
					}
					w.failed[key] = true
					w.log.Warn("resizing image failed; the original is served instead",
						src.label, ids[i], "kind", kind, "key", key, "err", err)
				} else {
					made++
				}
				if !w.pauseDone(ctx) {
					return made, true
				}
			}
		}
		after = ids[len(ids)-1]
	}
}

// pauseDone waits the pause after an image; false when ctx ended.
func (w *VariantWorker) pauseDone(ctx context.Context) bool {
	if w.pause <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(w.pause):
		return true
	}
}

// batch returns the next rows of query after id: their ids and per row a
// map of kind → key.
func (w *VariantWorker) batch(ctx context.Context, query string, after int64) ([]int64, []map[string]string, error) {
	rows, err := w.db.QueryContext(ctx, query, after, variantBatch)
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
