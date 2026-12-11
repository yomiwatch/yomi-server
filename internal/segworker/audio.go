package segworker

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/yomiwatch/yomi-server/internal/audioseg"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/segments"
)

// The audio source works per season: it fingerprints the played files of
// all episodes of a season and compares them (audioseg.Analyse), one ffmpeg
// at a time, after the per-file sources of a wake.
const (
	// audioBudget is how long one wake may spend on audio; the next wake
	// goes on. It is checked between seasons: a season once started is
	// finished (unless someone starts watching), so one large season can
	// run past it.
	audioBudget = 5 * time.Minute
	// watchingFor: progress stored this recently means someone is watching,
	// and the audio work waits.
	watchingFor = 60 * time.Second
	// minSeasonFiles: a season with fewer episode files has nothing to
	// compare.
	minSeasonFiles = 2
)

// audioFrom are the played files of the episodes the audio source looks
// at (i the episode, s its series, pf the file, l its audio lookup).
const audioFrom = `FROM items i JOIN files pf ON pf.id = ` + playedFile + `
	` + seriesJoin + `
	LEFT JOIN segment_lookups l ON l.file_id = pf.id AND l.source = 'audio'
	WHERE i.kind = 'episode' AND i.season > 0 AND s.id IS NOT NULL AND pf.problem = '' AND pf.probe_json != ''`

type seasonKey struct{ series, season int64 }

// audioFile is the played file of an episode.
type audioFile struct {
	fileID    int64
	path      string
	probeJSON string
}

// audio analyses due seasons until the budget of this wake is spent or
// someone watches. queued are the items queued for this wake; their
// seasons go first (also in later wakes, until done). sources are the
// enabled sources. more: seasons may still be due.
func (r *run) audio(ctx context.Context, queued []int64, sources []string) (more bool) {
	w := r.w
	w.mu.Lock()
	for _, id := range queued {
		if len(w.audioPending) < maxQueued {
			w.audioPending[id] = true
		}
	}
	pending := keys(w.audioPending)
	w.mu.Unlock()
	start := w.now()
	done := map[seasonKey]bool{}
	for w.now().Sub(start) < audioBudget {
		if ctx.Err() != nil {
			return true
		}
		k, isQueued, ok, err := w.nextSeason(ctx, pending, sources)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Warn("reading seasons for audio analysis failed", "err", err)
			}
			return false
		}
		if !isQueued && len(pending) > 0 {
			// No season of a queued item is due any more.
			w.mu.Lock()
			for _, id := range pending {
				delete(w.audioPending, id)
			}
			w.mu.Unlock()
			pending = nil
		}
		if !ok {
			return false
		}
		if done[k] {
			return false // still due after its analysis (storing failed): next wake
		}
		done[k] = true
		if !r.season(ctx, k, sources) {
			return true
		}
	}
	return true
}

// audioDue is true for a file (in audioFrom) due for audio analysis: no
// audio lookup, or an error older than @error.
const audioDue = `(l.file_id IS NULL OR l.result = 'error' AND l.checked_at <= @error)`

// nextSeason gives the next season due for audio analysis: one of its
// files has no audio lookup, or an error older than retryError. In order:
// seasons of queued items, seasons with an episode lacking a certain
// intro or certain credits from an enabled source, then newest added
// first (within a series the earlier season first, so a season's first
// episode can use the stored audio of the season before).
func (w *Worker) nextSeason(ctx context.Context, queued []int64, sources []string) (k seasonKey, isQueued, ok bool, err error) {
	errBefore := sql.Named("error", w.now().Add(-retryError).Unix())
	// Cheap first: most wakes nothing is due.
	var due bool
	if err := w.rd.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 `+audioFrom+` AND `+audioDue+`)`, errBefore).Scan(&due); err != nil || !due {
		return k, false, false, err
	}
	q, _ := json.Marshal(queued)
	src, _ := json.Marshal(sources)
	err = w.rd.QueryRowContext(ctx, `SELECT s.id, i.season,
			MAX(i.id IN (SELECT value FROM json_each(@queued))) AS queued,
			MAX((SELECT COUNT(DISTINCT sg.kind) FROM segments sg WHERE sg.file_id = pf.id AND sg.certain
				AND sg.kind IN ('intro', 'credits') AND sg.source IN (SELECT value FROM json_each(@sources))) < 2) AS lacking,
			MAX(i.added_at) AS newest
		`+audioFrom+`
		GROUP BY s.id, i.season
		HAVING MAX`+audioDue+`
		ORDER BY queued DESC, lacking DESC, newest DESC, s.id DESC, i.season
		LIMIT 1`, sql.Named("queued", string(q)), sql.Named("sources", string(src)), errBefore).
		Scan(&k.series, &k.season, &isQueued, new(bool), new(int64))
	if err == sql.ErrNoRows {
		return k, false, false, nil
	}
	return k, isQueued, err == nil, err
}

// seasonFiles are the played files of the episodes of season k, in
// episode order.
func (w *Worker) seasonFiles(ctx context.Context, k seasonKey) ([]audioFile, error) {
	return w.audioFiles(ctx, `AND s.id = ? AND i.season = ? ORDER BY i.episode IS NULL, i.episode, i.id`, k.series, k.season)
}

// lastBefore is the played file of the last episode of the season before
// k, or nil.
func (w *Worker) lastBefore(ctx context.Context, k seasonKey) (*audioFile, error) {
	fs, err := w.audioFiles(ctx, `AND s.id = ? AND i.season < ? ORDER BY i.season DESC, i.episode IS NULL, i.episode DESC, i.id DESC LIMIT 1`,
		k.series, k.season)
	if err != nil || len(fs) == 0 {
		return nil, err
	}
	return &fs[0], nil
}

func (w *Worker) audioFiles(ctx context.Context, where string, args ...any) ([]audioFile, error) {
	rows, err := w.rd.QueryContext(ctx, `SELECT pf.id, pf.path, pf.probe_json `+audioFrom+` `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []audioFile
	for rows.Next() {
		var f audioFile
		if err := rows.Scan(&f.fileID, &f.path, &f.probeJSON); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// season analyses the audio of season k and stores the result per file;
// false when it stopped (someone watches, or ctx ended) before storing.
func (r *run) season(ctx context.Context, k seasonKey, sources []string) bool {
	w := r.w
	files, err := w.seasonFiles(ctx, k)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("reading files for audio analysis failed", "err", err)
		}
		return false
	}
	if len(files) < minSeasonFiles {
		for _, f := range files {
			r.storeAudio(ctx, f.fileID, nil)
		}
		return true
	}
	// The episodes of this season get Intro and Skip from the other
	// sources (their audio rows are what this pass replaces); the episode
	// before from all of them, its own audio included.
	var others, all []segments.Source
	for _, id := range sources {
		all = append(all, segments.Source{ID: id, Enabled: true})
		if id != segments.SourceAudio {
			others = append(others, segments.Source{ID: id, Enabled: true})
		}
	}
	eps := make([]audioseg.Episode, len(files))
	failed := map[int64]bool{}
	for i, f := range files {
		ep, ok, stop := r.episode(ctx, f, others, true)
		if stop {
			return false
		}
		if !ok {
			failed[f.fileID] = true
		}
		eps[i] = ep
	}
	var before *audioseg.Episode
	prev, err := w.lastBefore(ctx, k)
	if err != nil && ctx.Err() == nil {
		w.log.Warn("reading files for audio analysis failed", "err", err)
	}
	if prev != nil {
		ep, ok, stop := r.episode(ctx, *prev, all, false)
		if stop {
			return false
		}
		if ok {
			before = &ep
		}
	}
	found := analyse(eps, before)
	for i, f := range files {
		if failed[f.fileID] {
			continue
		}
		var sane []segments.Segment
		for _, s := range found[f.fileID] {
			if segments.Sane(s, eps[i].DurationS) {
				sane = append(sane, s)
			}
		}
		if !r.storeAudio(ctx, f.fileID, sane) {
			return false
		}
	}
	return true
}

// analyse is audioseg.Analyse; tests look at what it gets.
var analyse = audioseg.Analyse

// episode fingerprints f and reads its stored segments of the sources
// given (merged). ok false: the file failed (marked error when mark is set; the
// last episode of the previous season is not). stop: someone watches or
// ctx ended; nothing is marked.
func (r *run) episode(ctx context.Context, f audioFile, others []segments.Source, mark bool) (ep audioseg.Episode, ok, stop bool) {
	w := r.w
	ep.FileID = f.fileID
	if w.watching(ctx) || ctx.Err() != nil {
		return ep, false, true
	}
	info, err := probe.Parse([]byte(f.probeJSON))
	if err != nil {
		w.log.Warn("reading the probe of a file failed", "file", f.fileID, "err", err)
		if mark {
			r.mark(ctx, f.fileID, segments.SourceAudio, resultError)
		}
		return ep, false, false
	}
	ep.DurationS = info.DurationS
	ep.Print, err = w.cfg.Print(ctx, f.fileID, f.path, info)
	if err != nil {
		if ctx.Err() != nil {
			return ep, false, true
		}
		w.log.Warn("fingerprinting audio failed", "file", f.fileID, "err", err)
		if mark {
			r.mark(ctx, f.fileID, segments.SourceAudio, resultError)
		}
		ep.Print = nil
		return ep, false, false
	}
	if len(others) == 0 {
		return ep, true, false
	}
	stored, err := segments.ForFile(ctx, w.rd, f.fileID, info.DurationS, others)
	if err != nil {
		if ctx.Err() != nil {
			return ep, false, true
		}
		w.log.Warn("reading stored segments failed", "file", f.fileID, "err", err)
		return ep, true, false // analysed without them
	}
	for _, s := range stored {
		// Credits count to the end of the file: a "next time" preview
		// after them holds the next episode's audio, no recap.
		end := info.DurationS
		if s.EndS != nil && s.Kind != segments.KindCredits {
			end = *s.EndS
		}
		span := audioseg.Span{StartS: s.StartS, EndS: end}
		switch s.Kind {
		case segments.KindIntro:
			if ep.Intro == nil {
				ep.Intro = &span
			} else { // parts of one intro: merged
				ep.Intro.StartS, ep.Intro.EndS = min(ep.Intro.StartS, span.StartS), max(ep.Intro.EndS, span.EndS)
			}
			ep.Skip = append(ep.Skip, span)
		case segments.KindRecap, segments.KindCredits, segments.KindPreview:
			ep.Skip = append(ep.Skip, span)
		}
	}
	return ep, true, false
}

// storeAudio stores the audio segments of a file: found with segments,
// else not_found. false when storing failed.
func (r *run) storeAudio(ctx context.Context, fileID int64, segs []segments.Segment) bool {
	w := r.w
	result := resultNotFound
	if len(segs) > 0 {
		result = resultFound
	}
	if err := segments.Replace(ctx, w.db, fileID, segments.SourceAudio, segs, result, w.now()); err != nil {
		if ctx.Err() == nil {
			w.log.Warn("storing segments failed", "file", fileID, "err", err)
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

// watching reports whether someone is watching: progress stored in the
// last watchingFor.
func (w *Worker) watching(ctx context.Context) bool {
	var yes bool
	err := w.rd.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM progress WHERE updated_at >= ?)`,
		w.now().Add(-watchingFor).Unix()).Scan(&yes)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("reading progress failed", "err", err)
		}
		return true // not known: wait
	}
	return yes
}

// audioCounts gives the episodes the audio source looks at, and of those
// the ones whose file has an audio lookup.
func (w *Worker) audioCounts(ctx context.Context) (checked, total int, err error) {
	err = w.rd.QueryRowContext(ctx, `SELECT COALESCE(SUM(l.file_id IS NOT NULL), 0), COUNT(*) `+audioFrom).Scan(&checked, &total)
	return checked, total, err
}
