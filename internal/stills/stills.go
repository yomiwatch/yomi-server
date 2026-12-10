// Package stills makes a still for episodes that have none (TMDB has no
// still, or the episode is not on TMDB): a frame from the video.
package stills

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

// Source is the items.still_src of a still made from the video. A TMDB
// still replaces it; TMDB having none keeps it.
const Source = "frame"

// position is where in the video the frame is taken, as a fraction of its
// length: past the recap and intro, early enough not to give much away.
const position = 0.2

const batchSize = 100

// Grabber writes a frame of a video as a JPEG (images.FFmpeg).
type Grabber interface {
	Frame(ctx context.Context, video string, at float64, prefilter, dst string) error
}

// Worker makes the missing stills in the background: one sweep after the
// startup delay and one after every Nudge, one episode at a time with a
// short pause. An episode waits for TMDB while it may still get a still
// from there (its series or episode is not matched yet). An episode that
// fails is not tried again until the next start.
type Worker struct {
	db        *sql.DB
	img       *images.Store
	grab      Grabber
	log       *slog.Logger
	nudge     chan struct{}
	pause     time.Duration
	tmdb      func() bool // whether TMDB is set up (a key): then episodes wait for matching
	onCreated func()      // after a sweep that made stills (e.g. to make their variants)

	failed map[int64]bool // only used by the goroutine that sweeps
}

// New creates a Worker. tmdb reports whether TMDB matching runs (a key is
// set); onCreated (may be nil, must not block) is called after a sweep made
// stills.
func New(db *sql.DB, img *images.Store, grab Grabber, tmdb func() bool, onCreated func(), log *slog.Logger) *Worker {
	return &Worker{db: db, img: img, grab: grab, log: log, nudge: make(chan struct{}, 1),
		pause: 500 * time.Millisecond, tmdb: tmdb, onCreated: onCreated, failed: map[int64]bool{}}
}

// Nudge asks for a sweep (soon after the current one, if one is running).
// It never blocks.
func (w *Worker) Nudge() {
	select {
	case w.nudge <- struct{}{}:
	default:
	}
}

// Run sweeps after delay and then after every Nudge, until ctx is done.
func (w *Worker) Run(ctx context.Context, delay time.Duration) {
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
			w.log.Info("stills made from episode videos", "episodes", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.nudge:
		}
	}
}

type episode struct {
	id        int64
	path      string
	probeJSON string
}

// Sweep makes the stills of all episodes that need one and returns how
// many it made.
func (w *Worker) Sweep(ctx context.Context) int {
	made := 0
	defer func() {
		if made > 0 && w.onCreated != nil {
			w.onCreated()
		}
	}()
	var after int64
	for {
		eps, err := w.batch(ctx, after)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Warn("looking up episodes without a still failed", "err", err)
			}
			return made
		}
		if len(eps) == 0 {
			return made
		}
		for _, e := range eps {
			if w.failed[e.id] {
				continue
			}
			ok, err := w.make(ctx, e)
			if ctx.Err() != nil {
				return made
			}
			if err != nil {
				w.failed[e.id] = true
				w.log.Warn("making a still from the video failed", "item", e.id, "path", e.path, "err", err)
			} else if ok {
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
		after = eps[len(eps)-1].id
	}
}

// batch returns the next episodes after id without a still, with their
// first file that has no problem. While TMDB matching runs, an episode is
// only taken once matching is done with it: it was matched (so TMDB has no
// still), or it, its season or its series was not recognised (or has a
// problem), or it has no episode number.
func (w *Worker) batch(ctx context.Context, after int64) ([]episode, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT e.id, f.path, f.probe_json FROM items e
		JOIN files f ON f.id = (SELECT MIN(id) FROM files WHERE item_id = e.id AND problem = '' AND probe_json != '')
		LEFT JOIN items z ON z.id = e.parent_id
		LEFT JOIN items s ON s.id = z.parent_id
		WHERE e.kind = 'episode' AND e.still = '' AND e.id > ?1 AND (NOT ?2
			OR e.tmdb_id IS NOT NULL OR e.status != 'ok' OR COALESCE(e.episode, 0) <= 0
			OR z.id IS NULL OR z.season IS NULL OR z.status != 'ok' OR s.id IS NULL OR s.status != 'ok')
		ORDER BY e.id LIMIT ?3`, after, w.tmdb(), batchSize)
	if err != nil {
		return nil, fmt.Errorf("look up episodes: %w", err)
	}
	defer rows.Close()
	var out []episode
	for rows.Next() {
		var e episode
		if err := rows.Scan(&e.id, &e.path, &e.probeJSON); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// make grabs the still of e and stores it; ok is false when the episode
// got a still meanwhile (or is gone).
func (w *Worker) make(ctx context.Context, e episode) (ok bool, err error) {
	info, err := probe.Parse([]byte(e.probeJSON))
	if err != nil {
		return false, fmt.Errorf("read probe: %w", err)
	}
	at := 0.0
	if info.DurationS > 0 {
		at = info.DurationS * position
	}
	prefilter := ""
	if info.Video.HDR != "" {
		prefilter = play.TonemapCPUChain
	}
	key, err := w.img.Create(".jpg", func(dst string) error {
		grab := func(at float64) error {
			err := w.grab.Frame(ctx, e.path, at, prefilter, dst)
			if err != nil && prefilter != "" && !errors.Is(err, images.ErrNoFrame) && ctx.Err() == nil {
				// An ffmpeg without zscale: a pale frame beats none.
				prefilter = ""
				err = w.grab.Frame(ctx, e.path, at, "", dst)
			}
			return err
		}
		err := grab(at)
		if errors.Is(err, images.ErrNoFrame) && at > 0 {
			// No keyframe after at (a wrong length): from the start.
			err = grab(0)
		}
		return err
	})
	if err != nil {
		return false, err
	}
	res, err := w.db.ExecContext(ctx, `UPDATE items SET still = ?, still_src = ? WHERE id = ? AND still = ''`, key, Source, e.id)
	if err != nil {
		w.img.Remove(key)
		return false, fmt.Errorf("store still: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		w.img.Remove(key)
		return false, nil
	}
	return true, nil
}
