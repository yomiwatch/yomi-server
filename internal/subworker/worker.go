// Package subworker finds subtitles for the played file of every movie and
// episode: it checks sidecars against the embedded reference subtitle and
// downloads missing languages from OpenSubtitles, at the configured times
// and on demand. It implements subsettings.Service for the admin API.
package subworker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/opensubtitles"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// Client is the part of the OpenSubtitles client the worker uses.
type Client interface {
	Login(ctx context.Context, username, password string) error
	Search(ctx context.Context, q opensubtitles.Query) ([]opensubtitles.Candidate, error)
	Download(ctx context.Context, fileID int64) ([]byte, opensubtitles.Quota, error)
	UserInfo(ctx context.Context) (opensubtitles.Quota, error)
}

// Extractor converts embedded text subtitle track index of a file to WebVTT
// (httpapi.API.SubtitleVTT: the playback cache and its worker limit).
type Extractor func(ctx context.Context, fileID int64, path string, index int) ([]byte, error)

// Config holds the worker's dependencies.
type Config struct {
	DB     *sql.DB // writer
	ReadDB *sql.DB // nil: DB
	// ConfigDir is Yomi's data folder; subtitles that cannot go next to
	// the video go to <ConfigDir>/subtitles/<fileID>/.
	ConfigDir string
	Extract   Extractor
	// NewClient makes an OpenSubtitles client for an API key; nil:
	// opensubtitles.New with UserAgent.
	NewClient func(apiKey string) Client
	UserAgent string // "Yomi v1.2.3"
	// MetadataLanguage gives the default subtitle language; nil: none.
	MetadataLanguage func(ctx context.Context) string
	Events           *events.Log // nil: no events
	Logger           *slog.Logger
	Now              func() time.Time
	Location         *time.Location                    // of the run times; nil: time.Local
	Hash             func(path string) (string, error) // nil: opensubtitles.MovieHash
	// RunBudget ends a scheduled run after this long (between two titles);
	// the next run goes on where it stopped. 0: no limit.
	RunBudget time.Duration
}

// Worker runs subtitle runs, one at a time.
type Worker struct {
	cfg   Config
	db    *sql.DB
	rd    *sql.DB
	cat   *catalog.Catalog
	store *subs.Store
	sync  syncer
	log   *slog.Logger
	now   func() time.Time
	loc   *time.Location

	wake chan struct{}

	mu           sync.Mutex
	pendingAll   bool
	pendingItems map[int64]bool
	running      bool
}

// New creates a worker; Run starts its schedule.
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
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	if cfg.Hash == nil {
		cfg.Hash = opensubtitles.MovieHash
	}
	if cfg.NewClient == nil {
		ua := cfg.UserAgent
		cfg.NewClient = func(key string) Client { return opensubtitles.New(key, ua) }
	}
	cat := catalog.New(cfg.DB, cfg.Now)
	cat.SetReader(cfg.ReadDB)
	return &Worker{cfg: cfg, db: cfg.DB, rd: cfg.ReadDB, cat: cat, store: subs.NewStore(cfg.ReadDB),
		sync: newAlignSyncer(), log: cfg.Logger, now: cfg.Now, loc: cfg.Location,
		wake: make(chan struct{}, 1), pendingItems: map[int64]bool{}}
}

func (w *Worker) metadataLanguage(ctx context.Context) string {
	if w.cfg.MetadataLanguage == nil {
		return ""
	}
	return w.cfg.MetadataLanguage(ctx)
}

func (w *Worker) getter(ctx context.Context) subsettings.Getter {
	return subsettings.DBGetter(ctx, w.rd)
}

func (w *Worker) enabled(ctx context.Context) bool {
	key, _, _ := subsettings.Credentials(w.getter(ctx))
	return key != ""
}

// --- schedule ---

// tick is how often the schedule looks at the clock and the settings, so a
// change of the run times takes effect within a minute.
const tick = time.Minute

// Run runs the schedule until ctx ends: a run at every configured time
// (local time), plus the runs SearchNow and Reject ask for.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	prev := w.now()
	if w.missedRun(ctx) { // Yomi was down at a run time: one run now
		w.mu.Lock()
		w.pendingAll = true
		w.mu.Unlock()
		w.nudge()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.wake:
		}
		// Soon after a media file's record is deleted, so the name is
		// not taken by someone else's file in between.
		if err := w.sweepOrphans(ctx); err != nil && ctx.Err() == nil {
			w.log.Warn("removing orphaned subtitle files failed", "err", err)
		}
		now := w.now()
		if w.due(w.times(ctx), prev, now) {
			w.mu.Lock()
			w.pendingAll = true
			w.mu.Unlock()
		}
		prev = now
		w.drain(ctx)
	}
}

func (w *Worker) times(ctx context.Context) []string { return subsettings.Times(w.getter(ctx)) }

// occurrences are the times of day on the dates of from and to.
func (w *Worker) occurrences(times []string, from, to time.Time) []time.Time {
	var out []time.Time
	for d := from.In(w.loc); ; d = d.AddDate(0, 0, 1) {
		y, m, day := d.Date()
		for _, s := range times {
			var hh, mm int
			if len(s) != 5 {
				continue
			}
			hh, mm = int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
			out = append(out, time.Date(y, m, day, hh, mm, 0, 0, w.loc))
		}
		if ty, tm, td := to.In(w.loc).Date(); y > ty || (y == ty && (m > tm || (m == tm && day >= td))) {
			break
		}
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// due reports whether a run time lies in (prev, now].
func (w *Worker) due(times []string, prev, now time.Time) bool {
	if now.Sub(prev) > 48*time.Hour { // clock jump: one run, not a backlog
		prev = now.Add(-tick)
	}
	for _, o := range w.occurrences(times, prev, now) {
		if o.After(prev) && !o.After(now) {
			return true
		}
	}
	return false
}

// lastRunKey keeps when the last full run started (Unix seconds).
const lastRunKey = "subtitle_last_run"

// missedRun reports whether the last run time before now came after the
// last full run (Yomi was down then). Without a recorded run nothing was
// missed.
func (w *Worker) missedRun(ctx context.Context) bool {
	v, ok := w.getter(ctx)(lastRunKey)
	if !ok {
		return false
	}
	last, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return false
	}
	now := w.now()
	var prev time.Time
	for _, o := range w.occurrences(w.times(ctx), now.AddDate(0, 0, -1), now) {
		if !o.After(now) {
			prev = o
		}
	}
	return !prev.IsZero() && prev.Unix() > last
}

func (w *Worker) noteFullRun(ctx context.Context, at time.Time) {
	if _, err := w.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, lastRunKey, strconv.FormatInt(at.Unix(), 10)); err != nil {
		w.log.Warn("storing the subtitle run time failed", "err", err)
	}
}

// nextRun is the first run time after now.
func (w *Worker) nextRun(times []string, now time.Time) time.Time {
	for _, o := range w.occurrences(times, now, now.AddDate(0, 0, 1)) {
		if o.After(now) {
			return o
		}
	}
	return time.Time{}
}

func (w *Worker) nudge() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// drain does the pending runs: asked-for items first, then the full run.
func (w *Worker) drain(ctx context.Context) {
	for ctx.Err() == nil {
		w.mu.Lock()
		all, items := w.pendingAll, w.pendingItems
		if !all && len(items) == 0 {
			w.mu.Unlock()
			return
		}
		var scope []int64
		if len(items) > 0 {
			for id := range items {
				scope = append(scope, id)
			}
			w.pendingItems = map[int64]bool{}
		} else {
			w.pendingAll = false
		}
		w.running = true
		w.mu.Unlock()
		_, _ = w.runAndRecord(ctx, scope)
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	}
}

// runAndRecord does one run and writes its event when it did something.
func (w *Worker) runAndRecord(ctx context.Context, scope []int64) (Stats, error) {
	started := w.now()
	st, err := w.run(ctx, scope)
	if errors.Is(err, subsettings.ErrOff) || ctx.Err() != nil {
		return st, err // off, or shutting down: nothing to report
	}
	if scope == nil {
		w.noteFullRun(ctx, started)
	}
	if err != nil && ctx.Err() == nil {
		w.log.Warn("subtitle run failed", "err", err)
	}
	if st.Found+st.NotFound+st.Checked == 0 && st.Stopped == "" {
		return st, err
	}
	w.log.Info("subtitle run", "found", st.Found, "notFound", st.NotFound, "checked", st.Checked,
		"corrected", st.Corrected, "outOfSync", st.OutOfSync, "stopped", st.Stopped)
	if w.cfg.Events == nil {
		return st, err
	}
	data := map[string]any{"found": st.Found, "notFound": st.NotFound, "checked": st.Checked,
		"corrected": st.Corrected, "outOfSync": st.OutOfSync}
	if st.Stopped != "" {
		data["stopped"] = st.Stopped
	}
	if err := w.cfg.Events.Add(context.WithoutCancel(ctx), events.Event{Kind: events.KindSubtitlesRun, Data: data}); err != nil {
		w.log.Warn("recording the subtitle run failed", "err", err)
	}
	return st, err
}

// --- quota ---

// quotaKey keeps today's download count, the last known remaining quota
// and when OpenSubtitles resets it (Unix seconds, 0: unknown):
// {"day": "2026-12-06", "downloaded": 3, "remaining": 17, "resetAt": 1796601600}.
const quotaKey = "subtitle_quota.opensubtitles"

type quotaState struct {
	Day        string `json:"day"`
	Downloaded int    `json:"downloaded"`
	Remaining  *int   `json:"remaining"`
	ResetAt    int64  `json:"resetAt,omitempty"`
}

func (w *Worker) quota(ctx context.Context) quotaState {
	var st quotaState
	if v, ok := w.getter(ctx)(quotaKey); ok {
		_ = json.Unmarshal([]byte(v), &st)
	}
	// OpenSubtitles counts downloads per UTC day.
	if today := w.now().UTC().Format(time.DateOnly); st.Day != today {
		st = quotaState{Day: today, Remaining: st.Remaining, ResetAt: st.ResetAt}
	}
	// Past the reset the remaining count is stale: unknown until the next
	// answer.
	if st.ResetAt != 0 && w.now().Unix() >= st.ResetAt {
		st.Remaining, st.ResetAt = nil, 0
	}
	return st
}

// noteQuota records what OpenSubtitles said about the quota; counted: a
// file was downloaded. A reset time is kept until a newer one comes;
// without any, the count expires at the next UTC midnight.
func (w *Worker) noteQuota(ctx context.Context, q opensubtitles.Quota, counted bool) {
	st := w.quota(ctx)
	if counted {
		st.Downloaded++
	}
	rem := max(q.Remaining, 0)
	st.Remaining = &rem
	switch {
	case !q.ResetAt.IsZero():
		st.ResetAt = q.ResetAt.Unix()
	case st.ResetAt == 0:
		// No reset time known (a login test): the count is good until the
		// next UTC midnight at most, the day OpenSubtitles counts by.
		y, m, d := w.now().UTC().Date()
		st.ResetAt = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Unix()
	}
	w.saveQuota(ctx, st)
}

func (w *Worker) saveQuota(ctx context.Context, st quotaState) {
	b, _ := json.Marshal(st)
	if _, err := w.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, quotaKey, string(b)); err != nil {
		w.log.Warn("storing the subtitle quota failed", "err", err)
	}
}

// --- subsettings.Service ---

var _ subsettings.Service = (*Worker)(nil)

// Test logs in with the stored account and reads its quota. Without an
// account it reports the last known quota.
func (w *Worker) Test(ctx context.Context) (subsettings.Quota, error) {
	key, user, pass := subsettings.Credentials(w.getter(ctx))
	if key == "" {
		return subsettings.Quota{}, subsettings.ErrOff
	}
	if user == "" {
		return subsettings.Quota{Remaining: w.quota(ctx).Remaining}, nil
	}
	c := w.cfg.NewClient(key)
	if err := c.Login(ctx, user, pass); err != nil {
		return subsettings.Quota{}, &subsettings.UpstreamError{Err: err}
	}
	q, err := c.UserInfo(ctx)
	if err != nil {
		return subsettings.Quota{}, &subsettings.UpstreamError{Err: err}
	}
	w.noteQuota(ctx, q, false)
	rem := max(q.Remaining, 0)
	return subsettings.Quota{Remaining: &rem}, nil
}

// Status reports the worker's state; ErrOff without a key.
func (w *Worker) Status(ctx context.Context) (subsettings.Status, error) {
	if !w.enabled(ctx) {
		return subsettings.Status{}, subsettings.ErrOff
	}
	q := w.quota(ctx)
	st := subsettings.Status{Enabled: true, DownloadedToday: q.Downloaded, Remaining: q.Remaining}
	if n := w.nextRun(w.times(ctx), w.now()); !n.IsZero() {
		st.NextRun = n.Unix()
	}
	w.mu.Lock()
	st.Running = w.running
	st.Queued = len(w.pendingItems)
	w.mu.Unlock()
	return st, nil
}

// SearchNow queues the played files of a movie, episode, season or series
// for a run right away (the back-off does not apply; the limits do).
func (w *Worker) SearchNow(ctx context.Context, itemID int64) error {
	if !w.enabled(ctx) {
		return subsettings.ErrOff
	}
	ids, err := w.playableItems(ctx, itemID)
	if err != nil {
		return err
	}
	w.queue(ids)
	return nil
}

// takePendingItems takes the items the admin asked for.
func (w *Worker) takePendingItems() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []int64
	for id := range w.pendingItems {
		out = append(out, id)
	}
	w.pendingItems = map[int64]bool{}
	return out
}

func (w *Worker) queue(ids []int64) {
	if len(ids) == 0 {
		return
	}
	w.mu.Lock()
	for _, id := range ids {
		w.pendingItems[id] = true
	}
	w.mu.Unlock()
	w.nudge()
}

// playableItems are the movie or episodes an item stands for.
func (w *Worker) playableItems(ctx context.Context, itemID int64) ([]int64, error) {
	rows, err := w.rd.QueryContext(ctx, `SELECT id FROM items WHERE id = ?1 AND kind IN ('movie', 'episode')
		UNION SELECT id FROM items WHERE parent_id = ?1 AND kind = 'episode'
		UNION SELECT e.id FROM items s JOIN items e ON e.parent_id = s.id
			WHERE s.parent_id = ?1 AND s.kind = 'season' AND e.kind = 'episode'`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Reject drops a subtitle and queues its file for the next candidate: a
// download or corrected copy is deleted with its file (Yomi's own), its
// OpenSubtitles file id is not tried again; a sidecar is only marked
// rejected (the file is never touched). It needs no key: without one the
// file is just not queued.
func (w *Worker) Reject(ctx context.Context, subtitleID int64) error {
	var s subs.Subtitle
	var byYomi int
	var origin sql.NullInt64
	var provider, ref string
	var itemID int64
	err := w.db.QueryRowContext(ctx, `SELECT s.id, s.file_id, s.kind, s.path, s.language, s.written_by_yomi, s.origin_id,
		s.provider, s.provider_ref, f.item_id FROM subtitles s JOIN files f ON f.id = s.file_id WHERE s.id = ?`, subtitleID).
		Scan(&s.ID, &s.FileID, &s.Kind, &s.Path, &s.Language, &byYomi, &origin, &provider, &ref, &itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return subsettings.ErrNotFound
	}
	if err != nil {
		return err
	}
	s.WrittenByYomi = byYomi != 0
	switch s.Kind {
	case "download":
		if provider == osProviderID && s.Language != "" {
			js, err := w.jobs(ctx, []int64{s.FileID})
			if err != nil {
				return err
			}
			j := js[jobKey{s.FileID, s.Language}]
			if j == nil {
				j = &job{fileID: s.FileID, language: s.Language}
			}
			j.reject(subprovider.RejectKey(provider, ref))
			j.result, j.nextTry = "rejected", 0
			if err := w.saveJob(ctx, j); err != nil {
				return err
			}
		}
		if err := w.deleteOwn(ctx, s.ID); err != nil {
			return err
		}
	case "corrected":
		if err := w.deleteOwn(ctx, s.ID); err != nil {
			return err
		}
		if origin.Valid {
			if _, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = 'rejected' WHERE id = ?`, origin.Int64); err != nil {
				return err
			}
		}
	default: // sidecar
		if err := w.deleteCopies(ctx, s.ID); err != nil {
			return err
		}
		if _, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = 'rejected' WHERE id = ?`, s.ID); err != nil {
			return err
		}
	}
	if w.enabled(ctx) {
		w.queue([]int64{itemID})
	}
	return nil
}
