package subworker

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
	"github.com/yomiwatch/yomi-server/internal/subsync"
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

// Why a run stopped early (the event's "stopped") or a provider was
// skipped for the rest of a run (a Skip's reason).
const (
	stopQuota        = "quota"
	stopUnavailable  = "unavailable"
	stopUnauthorized = "unauthorized"
	stopStorage      = "storage"
	stopTime         = "time" // the run's time budget (Config.RunBudget) is used up
)

// searchFailed marks a job a provider's search failed for (not a skip for
// the run): the job is tried again after retryLater.
const searchFailed = "search_failed"

// Stats are the counts of one run (the subtitles_run event).
type Stats struct {
	Found     int    `json:"found"`     // subtitles downloaded and stored
	NotFound  int    `json:"notFound"`  // file/language pairs that got nothing usable
	Checked   int    `json:"checked"`   // sidecars (and downloads of a replaced video) checked
	Corrected int    `json:"corrected"` // of which a corrected copy was made
	OutOfSync int    `json:"outOfSync"` // of which could not be fixed
	Stopped   string `json:"stopped"`   // "", quota, unavailable, unauthorized, storage, time
	// Skipped are the providers that dropped out of the run, in order.
	Skipped []Skip `json:"skipped,omitempty"`
}

// Skip is a provider left out for the rest of a run: quota, unavailable
// or unauthorized.
type Skip struct {
	Provider string `json:"provider"`
	Name     string `json:"name"` // the provider's display name (Info().Name)
	Reason   string `json:"reason"`
}

type refResult struct {
	cues []cue
	err  error
}

type speechResult struct {
	speech []subsync.Interval
	err    error
}

// runState is what one run keeps.
type runState struct {
	w      *Worker
	active []subsettings.ProviderState // in order
	// out are the providers skipped for the rest of the run: id to reason.
	out  map[string]string
	refs map[int64]refResult
	// audio: subtitles without a reference are checked against the audio
	// (Config.Speech is set and the setting is on).
	audio    bool
	speeches map[int64]speechResult
	// recheck are the files with a download stored unchecked for the
	// audio check, done right after the fetch.
	recheck       map[int64]bool
	audioFailures map[int64]bool
	hashes        map[int64]string
	stats         Stats
	jobs          map[jobKey]*job
	scoped        bool // asked for by the admin: back-offs do not apply
	// anyLanguage: subtitles in every known language are checked, not only
	// in the wanted ones (SyncNow).
	anyLanguage bool
	refFailures map[int64]bool
}

// skip leaves a provider out for the rest of the run (logged once).
func (r *runState) skip(id, reason string, err error) {
	if _, ok := r.out[id]; ok {
		return
	}
	r.out[id] = reason
	name := id
	for _, p := range r.active {
		if info := p.Provider.Info(); info.ID == id {
			name = info.Name
		}
	}
	r.stats.Skipped = append(r.stats.Skipped, Skip{id, name, reason})
	r.w.log.Info("subtitle provider skipped for this run", "provider", id, "reason", reason, "err", err)
}

// allOut reports whether every active provider is skipped; reason is the
// last skip's.
func (r *runState) allOut() (reason string, ok bool) {
	if len(r.stats.Skipped) == 0 {
		return "", false
	}
	for _, p := range r.active {
		if _, out := r.out[p.Provider.Info().ID]; !out {
			return "", false
		}
	}
	return r.stats.Skipped[len(r.stats.Skipped)-1].Reason, true
}

// errStop ends a run: quota, network or login trouble.
type errStop struct {
	reason string
	err    error
}

func (e errStop) Error() string { return "subtitle run stopped (" + e.reason + "): " + e.err.Error() }

// stopFor maps a provider error to a reason to skip the provider for the
// rest of the run; ok is false for an error that concerns only this
// candidate.
func stopFor(err error) (string, bool) {
	switch {
	case errors.Is(err, subprovider.ErrQuota):
		return stopQuota, true
	case errors.Is(err, subprovider.ErrUnauthorized), errors.Is(err, subprovider.ErrNotConfigured):
		return stopUnauthorized, true
	case errors.Is(err, subprovider.ErrUnavailable), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return stopUnavailable, true
	}
	return "", false
}

// run does one run over all files (scope nil: those whose back-off is
// over) or the played files of the given movies and episodes (back-off
// ignored: the admin asked). It returns the counts.
func (w *Worker) run(ctx context.Context, scope []int64) (Stats, error) {
	get := subsettings.DBGetter(ctx, w.rd)
	active := w.active(ctx)
	if len(active) == 0 {
		return Stats{}, subsettings.ErrOff
	}
	langs := subsettings.Languages(get, w.metadataLanguage(ctx))
	if err := w.cleanup(ctx); err != nil {
		w.log.Warn("subtitle cleanup failed", "err", err)
	}
	r := &runState{w: w, active: active, out: map[string]string{}, refs: map[int64]refResult{}, hashes: map[int64]string{},
		audio: w.cfg.Speech != nil && subsettings.AudioSync(get), speeches: map[int64]speechResult{}, recheck: map[int64]bool{}}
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
			if items := w.takePendingSync(); len(items) > 0 {
				st, err := w.check(ctx, items)
				r.stats.add(st)
				if err != nil {
					return r.stats, err
				}
			}
			if items := w.takePendingItems(); len(items) > 0 {
				st, err := w.run(ctx, items)
				r.stats.add(st)
				for _, s := range st.Skipped { // out for this run too
					if _, ok := r.out[s.Provider]; !ok {
						r.out[s.Provider] = s.Reason
					}
				}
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
			if reason, out := r.allOut(); out {
				r.stats.Stopped = reason
				return r.stats, nil
			}
			err := w.fetch(ctx, r, t, lang, j)
			if r.recheck[t.file.ID] && ctx.Err() == nil {
				// A download for the audio check: checked now.
				delete(r.recheck, t.file.ID)
				var lerr error
				if t.subs, lerr = w.store.ForFile(ctx, t.file.ID); lerr != nil {
					return r.stats, lerr
				}
				if w.checkSubs(ctx, r, t, langs) {
					if t.subs, lerr = w.store.ForFile(ctx, t.file.ID); lerr != nil {
						return r.stats, lerr
					}
				}
			}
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

// check is a run that only checks the subtitles of the played files of
// items again (SyncNow): every sidecar in a known language, also one that
// was checked before (its corrected copy is replaced), and the downloads
// that are still unchecked. No provider is needed and nothing is
// downloaded.
func (w *Worker) check(ctx context.Context, items []int64) (Stats, error) {
	get := subsettings.DBGetter(ctx, w.rd)
	r := &runState{w: w, out: map[string]string{}, refs: map[int64]refResult{}, hashes: map[int64]string{},
		audio: w.cfg.Speech != nil && subsettings.AudioSync(get), speeches: map[int64]speechResult{}, recheck: map[int64]bool{},
		scoped: true, anyLanguage: true}
	ts, err := w.targets(ctx, items)
	if err != nil {
		return r.stats, err
	}
	fileIDs := make([]int64, len(ts))
	for i, t := range ts {
		fileIDs[i] = t.file.ID
	}
	if r.jobs, err = w.jobs(ctx, fileIDs); err != nil {
		return r.stats, err
	}
	defer r.logReferenceFailures()
	for _, t := range ts {
		if ctx.Err() != nil {
			return r.stats, ctx.Err()
		}
		if _, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = 'unchecked', checked_mtime = 0, check_note = '',
			correction = '', score = NULL
			WHERE file_id = ? AND kind = 'sidecar' AND forced = 0 AND language != '' AND status != 'rejected'`, t.file.ID); err != nil {
			return r.stats, err
		}
		if t.subs, err = w.store.ForFile(ctx, t.file.ID); err != nil {
			return r.stats, err
		}
		w.checkSubs(ctx, r, t, nil)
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
	for _, k := range o.Skipped {
		if !slices.ContainsFunc(s.Skipped, func(x Skip) bool { return x.Provider == k.Provider }) {
			s.Skipped = append(s.Skipped, k)
		}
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
	if len(r.audioFailures) > 1 {
		r.w.log.Warn("speech could not be detected for the subtitle check", "files", len(r.audioFailures))
	}
}

// audioFailed notes a file whose speech could not be detected; the first
// is logged, the rest are counted (logReferenceFailures).
func (r *runState) audioFailed(fileID int64, err error) {
	if r.audioFailures == nil {
		r.audioFailures = map[int64]bool{}
	}
	if len(r.audioFailures) == 0 {
		r.w.log.Warn("speech could not be detected for the subtitle check; tried again in a day", "file", fileID, "err", err)
	}
	r.audioFailures[fileID] = true
}

// query is what to search for lang in t's file; the file hash is computed
// once per run ("" when the file cannot be read).
func (r *runState) query(t target, lang string) subprovider.Query {
	h, ok := r.hashes[t.file.ID]
	if !ok {
		var err error
		if h, err = r.w.cfg.Hash(t.file.Path); err != nil {
			h = ""
		}
		r.hashes[t.file.ID] = h
	}
	return subprovider.Query{Language: lang, Kind: t.kind, Path: t.file.Path, Hash: h,
		TMDBID: t.tmdbID, ParentTMDBID: t.seriesTMDB, Title: t.title, Year: t.year, Season: t.season, Episode: t.episode}
}

// hashOnly reports whether every candidate was found by the file hash
// (and there is one).
func hashOnly(cands []subprovider.Candidate) bool {
	for _, c := range cands {
		if !c.HashMatch {
			return false
		}
	}
	return len(cands) > 0
}

// errNoProvider is the error of a run that stopped because every
// provider was skipped.
var errNoProvider = errors.New("every subtitle provider is skipped")

// fetch searches, downloads and syncs subtitles for one file and language
// over the active providers in order: at most maxDownloads candidates in
// all, skipping rejected ones; the first usable one is kept. Quota,
// network and login trouble skip a provider for the rest of the run; when
// none is left the run stops (errStop). A file and language that got
// nothing usable from every provider is searched again after backOff; one
// a provider was skipped for is tried again next run, one a search failed
// for after retryLater.
func (w *Worker) fetch(ctx context.Context, r *runState, t target, lang string, j *job) error {
	// The reference is read once there is something to align (the first
	// usable download), not for titles the providers have nothing for.
	var ref []cue
	var refErr error
	refRead := false
	downloads, tried := 0, false
	var skipped []string // reasons of the providers skipped for this job
	seen := map[string]bool{}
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
	// done ends the job: the run stops once no provider is left.
	done := func(err error) error {
		if err != nil {
			return err
		}
		if reason, out := r.allOut(); out {
			return errStop{reason, errNoProvider}
		}
		return nil
	}
	// shutdown ends the job when ctx ends: what is downloaded is kept.
	shutdown := func(err error) error {
		if fallback != nil {
			if kerr := keep(*fallback); kerr != nil {
				return kerr
			}
		} else {
			j.lastTry = w.now().Unix()
			if serr := w.saveJob(context.WithoutCancel(ctx), j); serr != nil {
				w.log.Warn("saving a subtitle job failed", "err", serr)
			}
		}
		return errStop{stopUnavailable, err}
	}
	drop := func(id, reason string, err error) {
		r.skip(id, reason, err)
		skipped = append(skipped, r.out[id])
	}
providers:
	for _, p := range r.active {
		if downloads >= maxDownloads {
			break
		}
		info := p.Provider.Info()
		id := info.ID
		if reason, out := r.out[id]; out {
			skipped = append(skipped, reason)
			continue
		}
		// Hash matches that give nothing usable: searched again without
		// the hash (a provider looks by its other ids then).
		q := r.query(t, lang)
		for {
			cands, err := p.Provider.Search(ctx, p.Config, q)
			if err != nil {
				if ctx.Err() != nil {
					return shutdown(err)
				}
				if reason, ok := stopFor(err); ok {
					drop(id, reason, err)
					continue providers
				}
				w.log.Warn("subtitle search failed", "provider", id, "file", t.file.ID, "language", lang, "err", err)
				// Not "searched, nothing found": tried again in a day.
				skipped = append(skipped, searchFailed)
				continue providers
			}
			for _, c := range cands {
				if downloads >= maxDownloads {
					break
				}
				if reason, out := r.out[id]; out { // its quota ran out meanwhile
					skipped = append(skipped, reason)
					break
				}
				key := subprovider.RejectKey(id, c.Ref)
				if seen[key] || j.isRejected(key) {
					continue
				}
				seen[key] = true
				downloads++
				tried = true
				data, q, err := p.Provider.Download(ctx, p.Config, c)
				if info.Quota {
					switch {
					case err == nil || q.Counted: // a failure after it was counted: the file host
						w.noteQuota(ctx, id, q, true)
						if q.Remaining <= 0 {
							r.skip(id, stopQuota, subprovider.ErrQuota)
						}
					case errors.Is(err, subprovider.ErrQuota):
						w.noteQuota(ctx, id, q, false)
					}
				}
				if err != nil {
					// Transient trouble skips the provider; the candidate
					// stays eligible.
					if reason, ok := stopFor(err); ok {
						if !q.Counted {
							downloads-- // no download was spent: the slot stays for later providers
						}
						if ctx.Err() != nil {
							return shutdown(err)
						}
						drop(id, reason, err)
						break
					}
					w.log.Warn("subtitle download failed", "provider", id, "file", t.file.ID, "candidate", c.Ref, "err", err)
					j.reject(key)
					continue
				}
				text := subs.ToUTF8(data)
				format := sniffFormat(text)
				cues, err := parseCues(text, format)
				if err != nil || len(cues) == 0 {
					j.reject(key)
					continue
				}
				rec := record{kind: "download", language: lang, provider: id, providerRef: c.Ref, status: "unchecked"}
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
						return done(keep(pending{rec, out})) // checked_mtime 0: checked later
					}
				}
				rec.checked = w.now().Unix() // judged now (or nothing to judge against)
				if ref == nil && !r.audio {
					// Nothing to judge against: checked against the audio
					// once that is switched on.
					rec.note = reasonNoReference
				}
				if ref == nil && r.audio {
					// Against the audio after storing (checked_mtime 0): never
					// ruled out, so the first one is kept.
					rec.checked = 0
					r.recheck[t.file.ID] = true
				}
				if ref != nil {
					o := w.sync.sync(ref, cues)
					switch {
					case o.kind == noMatch:
						j.reject(key)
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
				return done(keep(pending{rec, out}))
			}
			if q.Hash == "" || !hashOnly(cands) || downloads >= maxDownloads {
				break
			}
			if _, out := r.out[id]; out {
				break
			}
			q.Hash = ""
		}
	}
	switch {
	case fallback != nil:
		return done(keep(*fallback))
	case len(skipped) > 0:
		// A provider was skipped: tried again next run; after a search
		// error in a day. The tries stay: this is not "nothing found".
		j.lastTry, j.nextTry = w.now().Unix(), 0
		if slices.Contains(skipped, searchFailed) {
			j.nextTry = w.now().Add(retryLater).Unix()
		}
		switch skipped[0] { // the first skipped provider's reason
		case stopQuota:
			j.result = "waiting_for_quota"
		case stopUnauthorized:
			j.result = "waiting_for_login"
		default: // unavailable or a search error
			j.result = "waiting_for_provider"
		}
		return done(w.saveJob(context.WithoutCancel(ctx), j))
	}
	r.stats.NotFound++
	if tried {
		return done(finish("no_match", backOff))
	}
	return done(finish("not_found", backOff))
}
