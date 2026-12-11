// Package segworker finds the segments (intro, recap, credits, preview) of
// the played file of every movie and episode: from the file's chapters and
// from TheIntroDB, per enabled source, paced and cached in segment_lookups.
// Items a TV opens are looked up first. It implements segsettings.Service.
package segworker

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segments"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
	"github.com/yomiwatch/yomi-server/internal/theintrodb"
)

const (
	// tick is how often the worker looks for files due for a lookup.
	tick = time.Minute
	// batchSize is how many files one wake looks up per source, besides
	// the queued ones.
	batchSize = 200
	// maxQueued bounds the items waiting in the queue.
	maxQueued = 1000
	// recent: files of items added this recently go first.
	recent = 7 * 24 * time.Hour

	// How long a lookup result holds before the file is looked up again.
	refreshFound    = 30 * 24 * time.Hour
	retryNotFound   = 7 * 24 * time.Hour
	retryGone       = 30 * 24 * time.Hour
	retryError      = time.Hour
	unauthorizedFor = 24 * time.Hour // a refused key is tried again after this (or when it changes)
)

// Lookup results (segment_lookups.result).
const (
	resultFound    = "found"
	resultNotFound = "not_found"
	resultGone     = "gone"
	resultError    = "error"
)

// Reasons a run stopped asking TheIntroDB (segments_run's stopped).
const (
	stoppedDailyLimit   = "daily_limit"
	stoppedUnauthorized = "unauthorized"
)

// Config holds the worker's dependencies.
type Config struct {
	DB     *sql.DB // writer
	ReadDB *sql.DB // nil: DB
	// FFprobe reads the chapters of files probed before chapters were stored.
	FFprobe string
	Client  *theintrodb.Client
	// Providers are the segment providers (the extra entries of the
	// Providers page); the theintrodb entry holds the API key.
	Providers []providers.Entry
	Events    *events.Log // nil: no events
	// Print fingerprints the audio of a file (fingerprint.Source.Print):
	// nil, nil without audio. It is called one file at a time.
	Print func(ctx context.Context, fileID int64, path string, info probe.Info) ([]uint32, error)
	// AudioAvailable: ffmpeg can fingerprint (fingerprint.Available).
	// False or a nil Print: the audio source does nothing.
	AudioAvailable bool
	Logger         *slog.Logger
	Now            func() time.Time
}

// Worker looks up segments, one wake at a time.
type Worker struct {
	cfg   Config
	db    *sql.DB
	rd    *sql.DB
	cat   *catalog.Catalog
	log   *slog.Logger
	now   func() time.Time
	batch int

	wake chan struct{}

	mu           sync.Mutex
	pending      map[int64]bool
	running      bool
	stoppedUntil time.Time      // TheIntroDB's daily limit
	windowUntil  time.Time      // TheIntroDB's 10 s window (a 429 that is not the daily limit)
	refusedKey   string         // the API key TheIntroDB refused
	refusedAt    time.Time      // zero: none refused
	acc          stats          // of the wakes since the last event
	audioPending map[int64]bool // queued items whose season audio analyses first
}

type stats struct {
	found, notFound int
	stopped         string
}

// New creates a worker; Run starts it. It reads a daily stop stored before
// a restart.
func New(cfg Config) *Worker {
	if cfg.ReadDB == nil {
		cfg.ReadDB = cfg.DB
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cat := catalog.New(cfg.DB, cfg.Now)
	cat.SetReader(cfg.ReadDB)
	w := &Worker{cfg: cfg, db: cfg.DB, rd: cfg.ReadDB, cat: cat, log: cfg.Logger, now: cfg.Now, batch: batchSize,
		wake: make(chan struct{}, 1), pending: map[int64]bool{}, audioPending: map[int64]bool{}}
	if v, ok := w.getter(context.Background())(segsettings.KeyStoppedUntil); ok {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			w.stoppedUntil = time.Unix(n, 0)
		}
	}
	return w
}

func (w *Worker) getter(ctx context.Context) subsettings.Getter {
	return subsettings.DBGetter(ctx, w.rd)
}

// Entry is TheIntroDB on the Providers page: added by default, an optional
// API key, and a test that makes one known lookup.
func Entry(client *theintrodb.Client) providers.Entry {
	return providers.Entry{
		ID: segments.SourceTheIntroDB, Name: "TheIntroDB", Kind: providers.KindSegments,
		Fields:    []subprovider.Field{{Name: "apiKey", Secret: true, Optional: true, Max: 256}},
		Removable: true,
		Test: func(ctx context.Context, cfg subprovider.Config) (*int, error) {
			if err := client.Test(ctx, cfg["apiKey"]); err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				// Refused or unreachable: the provider's answer (502).
				return nil, &subsettings.UpstreamError{Err: err}
			}
			return nil, nil
		},
		DefaultAdded: func(providers.Getter) bool { return true },
	}
}

// enabled are the ids of the sources to look up with, in order: chapters,
// the added segment providers the worker knows and audio (when
// available), switched on.
func (w *Worker) enabled(ctx context.Context) []string {
	var out []string
	for _, s := range segsettings.Sources(providers.Getter(w.getter(ctx)), w.cfg.Providers) {
		if s.Enabled && (s.ID == segments.SourceChapters || s.ID == segments.SourceTheIntroDB && w.cfg.Client != nil ||
			s.ID == segments.SourceAudio && w.audioAvailable()) {
			out = append(out, s.ID)
		}
	}
	return out
}

func (w *Worker) audioAvailable() bool { return w.cfg.AudioAvailable && w.cfg.Print != nil }

func (w *Worker) apiKey(ctx context.Context) string {
	e, ok := providers.Find(w.cfg.Providers, segments.SourceTheIntroDB)
	if !ok {
		return ""
	}
	return providers.Config(providers.Getter(w.getter(ctx)), e)["apiKey"]
}

// --- schedule ---

// Run looks for due files every tick and when an item is queued, until
// ctx ends.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.wake:
		}
		w.wakeUp(ctx)
	}
}

// Queue asks for a movie or episode to be looked up at the next wake,
// before the rest; it does not block.
func (w *Worker) Queue(itemID int64) {
	w.mu.Lock()
	if len(w.pending) < maxQueued {
		w.pending[itemID] = true
	}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// wakeUp does one round and writes the segments_run event when the
// backlog is done (or TheIntroDB stopped) and something was found.
func (w *Worker) wakeUp(ctx context.Context) {
	w.mu.Lock()
	w.running = true
	w.mu.Unlock()
	st, more := w.round(ctx)
	w.mu.Lock()
	w.running = false
	w.acc.found += st.found
	w.acc.notFound += st.notFound
	if st.stopped != "" {
		w.acc.stopped = st.stopped
	}
	acc := w.acc
	flush := ctx.Err() == nil && (!more || acc.stopped != "")
	if flush {
		w.acc = stats{}
	}
	w.mu.Unlock()
	if !flush || (acc.found == 0 && acc.stopped == "") {
		return
	}
	w.log.Info("segment run", "found", acc.found, "notFound", acc.notFound, "stopped", acc.stopped)
	if w.cfg.Events == nil {
		return
	}
	data := map[string]any{"found": acc.found, "notFound": acc.notFound}
	if acc.stopped != "" {
		data["stopped"] = acc.stopped
	}
	if err := w.cfg.Events.Add(context.WithoutCancel(ctx), events.Event{Kind: events.KindSegmentsRun, Data: data}); err != nil {
		w.log.Warn("recording the segment run failed", "err", err)
	}
}

// round looks up the queued items, then a batch of due files per source,
// then analyses the audio of due seasons. more: a source had a full
// batch, or audio stopped with seasons left, so more may be due.
func (w *Worker) round(ctx context.Context) (st stats, more bool) {
	w.mu.Lock()
	queued := keys(w.pending)
	w.pending = map[int64]bool{}
	w.mu.Unlock()
	enabled := w.enabled(ctx)
	if len(enabled) == 0 {
		return st, false
	}
	var sources []string // per file
	audio := false
	for _, src := range enabled {
		if src == segments.SourceAudio {
			audio = true
		} else {
			sources = append(sources, src)
		}
	}
	r := &run{w: w, st: &st, key: w.apiKey(ctx)}
	for i, id := range queued {
		f, err := w.cat.PlayableFile(ctx, id)
		if errors.Is(err, catalog.ErrNotFound) || err == nil && f.Problem != "" {
			continue // gone, or nothing to play
		}
		if err != nil {
			w.requeue(queued[i:])
			if ctx.Err() == nil {
				w.log.Warn("reading files for segments failed", "err", err)
			}
			return st, false
		}
		for _, src := range sources {
			if ctx.Err() != nil {
				w.requeue(queued[i:])
				return st, false
			}
			ts, err := w.targets(ctx, src, f.ID, 1)
			if err != nil {
				w.requeue(queued[i:])
				w.log.Warn("reading files for segments failed", "err", err)
				return st, false
			}
			for _, t := range ts {
				r.lookup(ctx, src, t)
			}
		}
	}
	for _, src := range sources {
		if src == segments.SourceTheIntroDB && !r.theIntroDBOn(ctx) {
			continue
		}
		ts, err := w.targets(ctx, src, 0, w.batch)
		if err != nil {
			w.log.Warn("reading files for segments failed", "err", err)
			return st, false
		}
		done := 0
		for _, t := range ts {
			if ctx.Err() != nil {
				return st, false
			}
			if !r.lookup(ctx, src, t) {
				break
			}
			done++
		}
		if done == w.batch {
			more = true
		}
	}
	if audio && ctx.Err() == nil && r.audio(ctx, queued, enabled) {
		more = true
	}
	return st, more
}

// requeue puts items back in the queue (a round that could not finish
// them).
func (w *Worker) requeue(ids []int64) {
	w.mu.Lock()
	for _, id := range ids {
		if len(w.pending) < maxQueued {
			w.pending[id] = true
		}
	}
	w.mu.Unlock()
}

func keys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	return out
}

// --- lookups ---

// run is one round's state.
type run struct {
	w   *Worker
	st  *stats
	key string
	// introOff: TheIntroDB is not asked for the rest of the round.
	introOff bool
}

// theIntroDBOn reports whether TheIntroDB may be asked now.
func (r *run) theIntroDBOn(ctx context.Context) bool {
	if r.introOff {
		return false
	}
	w := r.w
	now := w.now()
	w.mu.Lock()
	ended := false
	if now.Before(w.windowUntil) {
		w.mu.Unlock()
		return false
	}
	if !w.stoppedUntil.IsZero() {
		if now.Before(w.stoppedUntil) {
			w.mu.Unlock()
			return false
		}
		w.stoppedUntil, ended = time.Time{}, true
	}
	if !w.refusedAt.IsZero() {
		if r.key == w.refusedKey && now.Sub(w.refusedAt) < unauthorizedFor {
			w.mu.Unlock()
			return false
		}
		w.refusedAt, w.refusedKey = time.Time{}, ""
	}
	w.mu.Unlock()
	if ended {
		w.clearSetting(ctx, segsettings.KeyStoppedUntil)
	}
	return true
}

// lookup looks up one file with one source and stores the result; false
// when the source is not to be asked again this round.
func (r *run) lookup(ctx context.Context, source string, t target) bool {
	w := r.w
	info, err := probe.Parse([]byte(t.probeJSON))
	if err != nil {
		w.log.Warn("reading the probe of a file failed", "file", t.fileID, "err", err)
		r.mark(ctx, t.fileID, source, resultError) // tried again after the error interval
		return true
	}
	var segs []segments.Segment
	result := resultNotFound
	switch source {
	case segments.SourceChapters:
		chs := info.Chapters
		if !probe.HasChapterInfo([]byte(t.probeJSON)) {
			chs, err = probe.RunChapters(ctx, w.cfg.FFprobe, t.path)
			if err != nil {
				if ctx.Err() != nil {
					return false
				}
				w.log.Warn("reading chapters failed", "file", t.fileID, "err", err)
				r.mark(ctx, t.fileID, source, resultError)
				return true
			}
		}
		segs = segments.FromChapters(chs)
	case segments.SourceTheIntroDB:
		if !r.theIntroDBOn(ctx) {
			return false
		}
		q, ok := t.query(info.DurationS)
		if !ok {
			result = resultGone
			break
		}
		res, err := w.cfg.Client.Lookup(ctx, r.key, q)
		if err != nil {
			return r.introError(ctx, t, err)
		}
		result, segs = res.Status, res.Segments
	default:
		return false
	}
	sane := segs[:0:0]
	for _, s := range segs {
		if segments.Sane(s, info.DurationS) {
			sane = append(sane, s)
		}
	}
	switch {
	case result == resultGone:
		sane = nil
	case len(sane) > 0:
		result = resultFound
	default:
		result = resultNotFound // also "found" without a usable segment
	}
	if err := segments.Replace(ctx, w.db, t.fileID, source, sane, result, w.now()); err != nil {
		if ctx.Err() == nil {
			w.log.Warn("storing segments failed", "file", t.fileID, "err", err)
		}
		return false
	}
	if result == resultFound {
		r.st.found++
	} else {
		r.st.notFound++
	}
	return true
}

// introError handles a failed TheIntroDB lookup; false: stop asking it
// this round.
func (r *run) introError(ctx context.Context, t target, err error) bool {
	w := r.w
	var lim *theintrodb.LimitError
	switch {
	case ctx.Err() != nil:
	case errors.As(err, &lim) && lim.Daily:
		w.log.Info("TheIntroDB's daily limit reached", "until", lim.Until)
		w.mu.Lock()
		w.stoppedUntil = lim.Until
		w.mu.Unlock()
		w.setSetting(ctx, segsettings.KeyStoppedUntil, strconv.FormatInt(lim.Until.Unix(), 10))
		r.st.stopped = stoppedDailyLimit
	case lim != nil:
		// The 10 s window: not asked again before it ends (the client
		// only paces, and a queued item wakes the worker at once).
		w.mu.Lock()
		w.windowUntil = lim.Until
		w.mu.Unlock()
	case errors.Is(err, theintrodb.ErrUnauthorized):
		w.log.Warn("TheIntroDB refused the API key")
		w.mu.Lock()
		w.refusedKey, w.refusedAt = r.key, w.now()
		w.mu.Unlock()
		r.st.stopped = stoppedUnauthorized
	default:
		w.log.Warn("TheIntroDB lookup failed", "file", t.fileID, "err", err)
		r.mark(ctx, t.fileID, segments.SourceTheIntroDB, resultError)
	}
	r.introOff = true
	return false
}

// mark records a lookup result without touching the stored segments (an
// error keeps what an earlier lookup found).
func (r *run) mark(ctx context.Context, fileID int64, source, result string) {
	if _, err := r.w.db.ExecContext(ctx, `INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, ?, ?, ?)
		ON CONFLICT(file_id, source) DO UPDATE SET checked_at = excluded.checked_at, result = excluded.result`,
		fileID, source, r.w.now().Unix(), result); err != nil && ctx.Err() == nil {
		r.w.log.Warn("storing a segment lookup failed", "file", fileID, "err", err)
	}
}

func (w *Worker) setSetting(ctx context.Context, key, value string) {
	if _, err := w.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
		w.log.Warn("storing a setting failed", "key", key, "err", err)
	}
}

func (w *Worker) clearSetting(ctx context.Context, key string) {
	if _, err := w.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM settings WHERE key = ?`, key); err != nil {
		w.log.Warn("clearing a setting failed", "key", key, "err", err)
	}
}

// --- work list ---

// target is the played file of a movie or episode with what a lookup needs.
type target struct {
	fileID     int64
	path       string
	probeJSON  string
	kind       string
	tmdbID     sql.NullInt64 // movie
	seriesTMDB sql.NullInt64 // episode
	season     sql.NullInt64
	episode    sql.NullInt64
}

// query is the TheIntroDB query of t; false without a TMDB match (or an
// episode without its numbers).
func (t target) query(durationS float64) (theintrodb.Query, bool) {
	if t.kind == "movie" {
		return theintrodb.Query{TMDBID: t.tmdbID.Int64, DurationS: durationS}, t.tmdbID.Valid && t.tmdbID.Int64 > 0
	}
	if !t.seriesTMDB.Valid || t.seriesTMDB.Int64 <= 0 || !t.season.Valid || !t.episode.Valid {
		return theintrodb.Query{}, false
	}
	s, e := int(t.season.Int64), int(t.episode.Int64)
	return theintrodb.Query{TMDBID: t.seriesTMDB.Int64, Season: &s, Episode: &e, DurationS: durationS}, true
}

// playedFile is the id of the played file of item i (what
// catalog.PickPlayable picks: a good file with the widest video, else the
// first one with a problem).
const playedFile = `(SELECT f.id FROM files f WHERE f.item_id = i.id
	ORDER BY f.problem != '', COALESCE(f.video_width, 0) DESC, f.id LIMIT 1)`

// seriesJoin joins the series s of episode i (its parent, or its season's).
const seriesJoin = `LEFT JOIN items s ON i.kind = 'episode' AND s.kind = 'series' AND (s.id = i.parent_id
	OR s.id = (SELECT z.parent_id FROM items z WHERE z.id = i.parent_id AND z.kind = 'season'))`

// targets are up to limit played files due for a lookup by source, in
// order: items added in the last week, episodes of series a profile has
// progress in, then newest added first. fileID > 0: only that file (of a
// queued item). TheIntroDB gets only files with a TMDB match (and an
// episode's number): an item not matched yet is left for after its match,
// which forgets its lookups (segments.ForgetItem).
func (w *Worker) targets(ctx context.Context, source string, fileID int64, limit int) ([]target, error) {
	now := w.now()
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	file := `pf.id = ` + playedFile
	if fileID > 0 {
		file = `pf.id = @file AND pf.item_id = i.id`
	}
	q := `WITH watched(id) AS (
			SELECT DISTINCT CASE WHEN z.kind = 'season' THEN z.parent_id ELSE pe.parent_id END
			FROM progress p JOIN items pe ON pe.id = p.item_id AND pe.kind = 'episode'
			LEFT JOIN items z ON z.id = pe.parent_id)
		SELECT pf.id, pf.path, pf.probe_json, i.kind, i.tmdb_id, s.tmdb_id, i.season, i.episode
		FROM items i JOIN files pf ON ` + file + `
		` + seriesJoin + `
		LEFT JOIN segment_lookups l ON l.file_id = pf.id AND l.source = @source
		WHERE i.kind IN ('movie', 'episode') AND pf.problem = '' AND pf.probe_json != ''
			AND (@source != @intro OR i.kind = 'movie' AND i.tmdb_id > 0
				OR i.kind = 'episode' AND s.tmdb_id > 0 AND i.season IS NOT NULL AND i.episode IS NOT NULL)
			AND (l.file_id IS NULL OR l.checked_at <= CASE l.result
				WHEN 'found' THEN @found WHEN 'not_found' THEN @notFound WHEN 'gone' THEN @gone ELSE @error END)
		ORDER BY i.added_at >= @recent DESC, COALESCE(s.id IN (SELECT id FROM watched), 0) DESC, i.added_at DESC, i.id DESC
		LIMIT @limit`
	rows, err := w.rd.QueryContext(ctx, q, sql.Named("file", fileID), sql.Named("source", source),
		sql.Named("intro", segments.SourceTheIntroDB),
		sql.Named("found", ago(refreshFound)), sql.Named("notFound", ago(retryNotFound)),
		sql.Named("gone", ago(retryGone)), sql.Named("error", ago(retryError)),
		sql.Named("recent", ago(recent)), sql.Named("limit", limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.fileID, &t.path, &t.probeJSON, &t.kind, &t.tmdbID, &t.seriesTMDB, &t.season, &t.episode); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- segsettings.Service ---

var _ segsettings.Service = (*Worker)(nil)

// Status reports the worker's state: how many movies and episodes have a
// playable file, how many of those files have a segment of an enabled
// source, and the queue and daily stop.
func (w *Worker) Status(ctx context.Context) (segsettings.Status, error) {
	var st segsettings.Status
	now := w.now()
	w.mu.Lock()
	st.Running = w.running
	st.Queued = len(w.pending)
	if now.Before(w.stoppedUntil) {
		st.StoppedUntil = w.stoppedUntil.Unix()
	}
	w.mu.Unlock()
	srcs := w.enabled(ctx)
	st.Enabled = len(srcs) > 0
	with := `0`
	args := []any{}
	if len(srcs) > 0 {
		with = `EXISTS (SELECT 1 FROM segments sg WHERE sg.file_id = pf.id AND sg.source IN (?` + strings.Repeat(`,?`, len(srcs)-1) + `))`
		for _, s := range srcs {
			args = append(args, s)
		}
	}
	err := w.rd.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(`+with+`), 0)
		FROM items i JOIN files pf ON pf.id = `+playedFile+`
		WHERE i.kind IN ('movie', 'episode') AND pf.problem = ''`, args...).Scan(&st.Files, &st.WithSegments)
	if err != nil {
		return st, err
	}
	st.AudioAvailable = w.audioAvailable()
	st.AudioChecked, st.AudioTotal, err = w.audioCounts(ctx)
	return st, err
}
