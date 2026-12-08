package subworker

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/opensubtitles"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

const (
	// maxDownloads is the most candidates downloaded per file and language
	// in one run, so a hopeless title cannot drain the quota.
	maxDownloads = 3
	// backOff: a file and language without a usable subtitle is searched
	// again after this.
	backOff = 7 * 24 * time.Hour
	// retryLater: a failure on Yomi's side (no reference, disk) is retried
	// after this.
	retryLater = 24 * time.Hour
)

// Why a run stopped early (the event's "stopped").
const (
	stopQuota        = "quota"
	stopUnavailable  = "unavailable"
	stopUnauthorized = "unauthorized"
	stopStorage      = "storage"
	stopTime         = "time" // the run's time budget (Config.RunBudget) is used up
)

// Stats are the counts of one run (the subtitles_run event).
type Stats struct {
	Found     int    `json:"found"`     // subtitles downloaded and stored
	NotFound  int    `json:"notFound"`  // file/language pairs that got nothing usable
	Checked   int    `json:"checked"`   // sidecars (and downloads of a replaced video) checked
	Corrected int    `json:"corrected"` // of which a corrected copy was made
	OutOfSync int    `json:"outOfSync"` // of which could not be fixed
	Stopped   string `json:"stopped"`   // "", quota, unavailable, unauthorized, storage, time
}

type refResult struct {
	cues []cue
	err  error
}

// runState is what one run keeps.
type runState struct {
	w      *Worker
	client Client
	login  bool // logged in (or no account to log in with)
	user   string
	pass   string
	refs   map[int64]refResult
	hashes map[int64]string
	stats  Stats
	jobs   map[jobKey]*job
	scoped bool // asked for by the admin: back-offs do not apply
	// quotaOut: the last download said none are left.
	quotaOut    bool
	refFailures map[int64]bool
}

// errStop ends a run: quota, network or login trouble.
type errStop struct {
	reason string
	err    error
}

func (e errStop) Error() string { return "subtitle run stopped (" + e.reason + "): " + e.err.Error() }

// stopFor maps an OpenSubtitles error to a reason to stop the run; ok is
// false for an error that concerns only this candidate.
func stopFor(err error) (string, bool) {
	switch {
	case errors.Is(err, opensubtitles.ErrQuota):
		return stopQuota, true
	case errors.Is(err, opensubtitles.ErrUnauthorized):
		return stopUnauthorized, true
	case errors.Is(err, opensubtitles.ErrUnavailable), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return stopUnavailable, true
	}
	return "", false
}

// run does one run over all files (scope nil: those whose back-off is
// over) or the played files of the given movies and episodes (back-off
// ignored: the admin asked). It returns the counts.
func (w *Worker) run(ctx context.Context, scope []int64) (Stats, error) {
	get := subsettings.DBGetter(ctx, w.rd)
	key, user, pass := subsettings.Credentials(get)
	if key == "" {
		return Stats{}, subsettings.ErrOff
	}
	langs := subsettings.Languages(get, w.metadataLanguage(ctx))
	if err := w.cleanup(ctx); err != nil {
		w.log.Warn("subtitle cleanup failed", "err", err)
	}
	r := &runState{w: w, refs: map[int64]refResult{}, hashes: map[int64]string{}, user: user, pass: pass}
	if len(langs) == 0 {
		return r.stats, nil
	}
	ts, err := w.targets(ctx, scope)
	if err != nil {
		return r.stats, err
	}
	fileIDs := make([]int64, len(ts))
	for i, t := range ts {
		fileIDs[i] = t.file.ID
	}
	jobs, err := w.jobs(ctx, fileIDs)
	if err != nil {
		return r.stats, err
	}
	r.jobs, r.scoped = jobs, scope != nil
	defer r.logReferenceFailures()
	start := w.now()
	served := map[int64]bool{} // items an asked-for run took care of meanwhile
	// One title at a time: its subtitles are checked (a checked sidecar
	// decides whether a download is needed), then the missing languages
	// are fetched. On a big first run what the admin asks for meanwhile
	// goes first, between two titles.
	for i, t := range ts {
		if ctx.Err() != nil {
			return r.stats, ctx.Err()
		}
		if scope == nil {
			if items := w.takePendingItems(); len(items) > 0 {
				st, err := w.run(ctx, items)
				r.stats.add(st)
				for _, id := range items {
					served[id] = true
				}
				if st.Stopped != "" || err != nil {
					return r.stats, err
				}
			}
			if served[t.itemID] {
				continue
			}
			if b := w.cfg.RunBudget; b > 0 && i > 0 && w.now().Sub(start) >= b {
				r.stats.Stopped = stopTime
				return r.stats, nil
			}
		}
		if w.checkSubs(ctx, r, t, langs) {
			if t.subs, err = w.store.ForFile(ctx, t.file.ID); err != nil {
				return r.stats, err
			}
		}
		now := w.now().Unix()
		for _, lang := range langs {
			if covered(t, lang) {
				continue
			}
			j := jobs[jobKey{t.file.ID, lang}]
			if j == nil {
				j = &job{fileID: t.file.ID, language: lang}
			}
			if scope == nil && j.nextTry > now {
				continue
			}
			if r.quotaOut {
				r.stats.Stopped = stopQuota
				return r.stats, nil
			}
			if r.client == nil {
				r.client = w.cfg.NewClient(key)
			}
			err := w.fetch(ctx, r, t, lang, j)
			var stop errStop
			if errors.As(err, &stop) {
				if ctx.Err() != nil { // shutting down: not a reason to report
					return r.stats, ctx.Err()
				}
				r.stats.Stopped = stop.reason
				w.log.Info("subtitle run stopped", "reason", stop.reason, "err", stop.err)
				return r.stats, nil
			}
			if err != nil {
				return r.stats, err
			}
		}
	}
	return r.stats, nil
}

func (s *Stats) add(o Stats) {
	s.Found += o.Found
	s.NotFound += o.NotFound
	s.Checked += o.Checked
	s.Corrected += o.Corrected
	s.OutOfSync += o.OutOfSync
	if o.Stopped != "" {
		s.Stopped = o.Stopped
	}
}

// referenceFailed notes a file whose reference could not be extracted;
// the first is logged, the rest are counted (logReferenceFailures).
func (r *runState) referenceFailed(fileID int64, err error) {
	if r.refFailures == nil {
		r.refFailures = map[int64]bool{}
	}
	if len(r.refFailures) == 0 {
		r.w.log.Warn("subtitle reference could not be extracted; tried again in a day", "file", fileID, "err", err)
	}
	r.refFailures[fileID] = true
}

func (r *runState) logReferenceFailures() {
	if len(r.refFailures) > 1 {
		r.w.log.Warn("subtitle references could not be extracted", "files", len(r.refFailures))
	}
}

// candidates returns the next search's candidates for lang: by hash first,
// then by TMDB ids; nil when both were used.
func (w *Worker) search(ctx context.Context, r *runState, t target, lang string, step int) ([]opensubtitles.Candidate, error) {
	q := opensubtitles.Query{Languages: []string{lang}}
	switch step {
	case 0:
		h, ok := r.hashes[t.file.ID]
		if !ok {
			var err error
			if h, err = w.cfg.Hash(t.file.Path); err != nil {
				h = ""
			}
			r.hashes[t.file.ID] = h
		}
		if h == "" {
			return nil, nil
		}
		q.MovieHash = h
	case 1:
		switch {
		case t.kind == "movie" && t.tmdbID > 0:
			q.TMDBID = t.tmdbID
		case t.kind == "episode" && t.seriesTMDB > 0 && t.season > 0 && t.episode > 0:
			q.ParentTMDBID, q.Season, q.Episode = t.seriesTMDB, t.season, t.episode
		default:
			return nil, nil
		}
	}
	if !r.login {
		if r.user != "" {
			if err := r.client.Login(ctx, r.user, r.pass); err != nil {
				return nil, err
			}
		}
		r.login = true
	}
	return r.client.Search(ctx, q)
}

// candLang is the ISO 639-1 code of an OpenSubtitles language ("pt-BR").
func candLang(l string) string {
	base, _, _ := strings.Cut(l, "-")
	return subs.ISO1(base)
}

// fetch searches, downloads and syncs subtitles for one file and language:
// at most maxDownloads candidates, skipping rejected ones. Quota, network
// and login trouble stop the run (errStop) without a back-off; a file and
// language that got nothing usable is searched again after backOff.
func (w *Worker) fetch(ctx context.Context, r *runState, t target, lang string, j *job) error {
	// The reference is read once there is something to align (the first
	// usable download), not for titles OpenSubtitles has nothing for.
	var ref []cue
	var refErr error
	refRead := false
	downloads, tried := 0, false
	seen := map[int64]bool{}
	finish := func(result string, next time.Duration) error {
		j.lastTry, j.result = w.now().Unix(), result
		j.nextTry = 0
		if next > 0 {
			j.tries++
			j.nextTry = w.now().Add(next).Unix()
		} else if result == "found" {
			j.tries = 0
		}
		return w.saveJob(context.WithoutCancel(ctx), j)
	}
	// pending is a download to store; fallback the first one the check
	// could not judge.
	type pending struct {
		rec  record
		data []byte
	}
	var fallback *pending
	keep := func(p pending) error {
		// Not cancelled halfway: the download is paid for.
		if _, err := w.storeDownload(context.WithoutCancel(ctx), t, p.rec, p.data); err != nil {
			w.log.Warn("storing a subtitle failed", "file", t.file.ID, "err", err)
			j.result, j.lastTry, j.nextTry = "write_failed", w.now().Unix(), w.now().Add(retryLater).Unix()
			if serr := w.saveJob(context.WithoutCancel(ctx), j); serr != nil {
				w.log.Warn("saving a subtitle job failed", "err", serr)
			}
			return errStop{stopStorage, err}
		}
		r.stats.Found++
		if refErr != nil { // kept unchecked; checked once the reference reads
			j.result, j.lastTry, j.nextTry = "reference_failed", w.now().Unix(), w.now().Add(retryLater).Unix()
			return w.saveJob(context.WithoutCancel(ctx), j)
		}
		return finish("found", 0)
	}
	stop := func(err error) error {
		reason, _ := stopFor(err)
		if fallback != nil { // already downloaded: kept before stopping
			if kerr := keep(*fallback); kerr != nil {
				return kerr
			}
			return errStop{reason, err}
		}
		j.lastTry = w.now().Unix()
		if reason == stopQuota {
			j.result = "waiting_for_quota"
		}
		if serr := w.saveJob(context.WithoutCancel(ctx), j); serr != nil {
			w.log.Warn("saving a subtitle job failed", "err", serr)
		}
		return errStop{reason, err}
	}
	for step := 0; step < 2 && downloads < maxDownloads; step++ {
		cands, err := w.search(ctx, r, t, lang, step)
		if err != nil {
			if _, ok := stopFor(err); ok {
				return stop(err)
			}
			w.log.Warn("subtitle search failed", "file", t.file.ID, "language", lang, "err", err)
			continue
		}
		for _, c := range cands {
			if downloads >= maxDownloads {
				break
			}
			if r.quotaOut {
				return stop(opensubtitles.ErrQuota)
			}
			if seen[c.FileID] || j.isRejected(osKey(c.FileID)) || candLang(c.Language) != lang {
				continue
			}
			seen[c.FileID] = true
			downloads++
			tried = true
			data, q, err := r.client.Download(ctx, c.FileID)
			if err != nil {
				switch {
				case q.Counted: // the file host failed after /download counted it
					w.noteQuota(ctx, q, true)
					r.quotaOut = q.Remaining <= 0
				case errors.Is(err, opensubtitles.ErrQuota):
					w.noteQuota(ctx, q, false)
				}
				// Transient trouble stops the run; the candidate stays
				// eligible.
				if _, ok := stopFor(err); ok {
					return stop(err)
				}
				w.log.Warn("subtitle download failed", "file", t.file.ID, "candidate", c.FileID, "err", err)
				j.reject(osKey(c.FileID))
				continue
			}
			w.noteQuota(ctx, q, true)
			r.quotaOut = q.Remaining <= 0
			text := subs.ToUTF8(data)
			format := sniffFormat(text)
			cues, err := parseCues(text, format)
			if err != nil || len(cues) == 0 {
				j.reject(osKey(c.FileID))
				continue
			}
			rec := record{kind: "download", language: lang, osFileID: c.FileID, status: "unchecked"}
			out := text
			if format != "srt" {
				out = srtBytes(cues)
			}
			if !refRead {
				ref, refErr = r.reference(ctx, t.file)
				if ctx.Err() != nil {
					// Shutting down right after a paid download: kept
					// unchecked (checked_mtime 0: checked next run).
					if kerr := keep(pending{rec, out}); kerr != nil {
						return kerr
					}
					return errStop{stopUnavailable, ctx.Err()}
				}
				refRead = true
				if refErr != nil {
					r.referenceFailed(t.file.ID, refErr)
					return keep(pending{rec, out}) // checked_mtime 0: checked later
				}
			}
			rec.checked = w.now().Unix() // judged now (or nothing to judge against)
			if ref != nil {
				o := w.sync.sync(ref, cues)
				switch {
				case o.kind == noMatch:
					j.reject(osKey(c.FileID))
					continue
				case o.kind == unchecked && o.reason != reasonReferenceSparse:
					// Not judged (too few cues, an alignment error): kept as
					// unchecked unless a later candidate aligns.
					if fallback == nil {
						fallback = &pending{rec, out}
					}
					continue
				case o.kind == inSync:
					rec.status, rec.correction, rec.score = "in_sync", o.correction, &o.score
				case o.kind == corrected:
					rec.status, rec.correction, rec.score = "in_sync", o.correction, &o.score
					out = srtBytes(o.cues)
				}
			}
			return keep(pending{rec, out})
		}
	}
	if fallback != nil {
		return keep(*fallback)
	}
	r.stats.NotFound++
	if tried {
		return finish("no_match", backOff)
	}
	return finish("not_found", backOff)
}
