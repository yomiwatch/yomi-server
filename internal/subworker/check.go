package subworker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsync"
)

// referenceTrack picks the embedded text subtitle to sync against: not
// forced, English first, then the original language (taken from the
// default audio track, else the first), then any. ok is false without one.
func referenceTrack(info probe.Info) (probe.Subtitle, bool) {
	var text []probe.Subtitle
	for _, s := range info.Subtitles {
		if !s.Image && play.IsTextSubtitle(s.Codec) && !s.Forced {
			text = append(text, s)
		}
	}
	if len(text) == 0 {
		return probe.Subtitle{}, false
	}
	original := ""
	for i, a := range info.Audio {
		if a.Default || (i == 0 && original == "") {
			original = subs.ISO1(a.Language)
		}
		if a.Default {
			break
		}
	}
	for _, want := range []string{"en", original} {
		if want == "" {
			continue
		}
		if i := slices.IndexFunc(text, func(s probe.Subtitle) bool { return subs.ISO1(s.Language) == want }); i >= 0 {
			return text[i], true
		}
	}
	return text[0], true
}

// reference returns the reference cues of a file (nil when it has no
// usable embedded text subtitle), extracted once per run.
func (r *runState) reference(ctx context.Context, f catalog.File) ([]cue, error) {
	if c, ok := r.refs[f.ID]; ok {
		return c.cues, c.err
	}
	var cues []cue
	var err error
	if tr, ok := referenceTrack(f.Info); ok {
		var vtt []byte
		vtt, err = r.w.cfg.Extract(ctx, f.ID, f.Path, tr.Index)
		if err == nil {
			if cues, err = parseCues(vtt, "vtt"); isNoCues(err) {
				cues, err = nil, nil // an empty track: no reference
			}
		}
		if err != nil {
			err = fmt.Errorf("reference subtitle (track %d): %w", tr.Index, err)
		}
	}
	if ctx.Err() == nil { // do not remember an interruption
		r.refs[f.ID] = refResult{cues, err}
	}
	return cues, err
}

// speech returns the speech of a file's audio (nil without audio),
// detected once per run.
func (r *runState) speech(ctx context.Context, f catalog.File) ([]subsync.Interval, error) {
	if c, ok := r.speeches[f.ID]; ok {
		return c.speech, c.err
	}
	sp, err := r.w.cfg.Speech(ctx, f.ID, f.Path, f.Info)
	if err != nil {
		err = fmt.Errorf("speech: %w", err)
	}
	if ctx.Err() == nil { // do not remember an interruption
		r.speeches[f.ID] = speechResult{sp, err}
	}
	return sp, err
}

// retryJob records that the check of fileID's subtitle in lang failed on
// Yomi's side (result reference_failed or audio_failed): tried again after
// retryLater.
func (w *Worker) retryJob(ctx context.Context, r *runState, fileID int64, lang, result string) {
	j := r.jobs[jobKey{fileID, lang}]
	if j == nil {
		j = &job{fileID: fileID, language: lang}
		r.jobs[jobKey{fileID, lang}] = j
	}
	j.result, j.lastTry, j.nextTry = result, w.now().Unix(), w.now().Add(retryLater).Unix()
	if err := w.saveJob(ctx, j); err != nil {
		w.log.Warn("saving a subtitle job failed", "err", err)
	}
}

// checkSubs checks each sidecar of the played file in a wanted language
// once per file version (status unchecked and never checked): in sync,
// corrected (copy in Yomi's folder), out of sync, or unchecked without a
// reference. Without a reference it is checked against the audio when that
// is on (never out of sync then). A download not checked yet (its video was
// replaced, the reference or speech could not be read, or it waits for the
// audio check) is aligned again too, without using the quota. It reports
// whether anything changed.
func (w *Worker) checkSubs(ctx context.Context, r *runState, t target, langs []string) bool {
	changed := false
	for _, s := range t.subs {
		// One left unchecked for want of a reference (before audio sync,
		// or while it was off) is checked against the audio now.
		retry := r.audio && s.CheckNote == reasonNoReference
		if (s.Kind != "sidecar" && s.Kind != "download") || s.Forced || s.Status != "unchecked" || (s.CheckedMtime != 0 && !retry) ||
			s.Language == "" || (!r.anyLanguage && !slices.Contains(langs, s.Language)) || (s.Kind == "download" && !s.WrittenByYomi) {
			continue
		}
		if ctx.Err() != nil {
			return changed
		}
		fi, err := os.Stat(s.Path)
		if err != nil {
			continue // gone: the next scan (or cleanup) removes it
		}
		mtime := fi.ModTime().Unix()
		j := r.jobs[jobKey{t.file.ID, s.Language}]
		if j != nil && (j.result == "reference_failed" || j.result == "audio_failed") && j.nextTry > w.now().Unix() && !r.scoped {
			continue // backed off
		}
		ref, err := r.reference(ctx, t.file)
		if err != nil {
			if ctx.Err() != nil {
				return changed
			}
			r.referenceFailed(t.file.ID, err)
			w.retryJob(ctx, r, t.file.ID, s.Language, "reference_failed")
			continue
		}
		var o outcome
		if ref == nil && !r.audio {
			o = outcome{kind: unchecked, reason: reasonNoReference}
		} else {
			raw, err := subs.ReadFile(s.Path)
			if err != nil {
				w.log.Warn("subtitle check: reading a subtitle failed", "path", s.Path, "err", err)
				continue
			}
			cues, err := parseCues(subs.ToUTF8(raw), formatOf(s.Path))
			if err != nil {
				cues = nil
			}
			switch {
			case ref != nil:
				o = w.sync.sync(ref, cues)
			case len(cues) == 0: // nothing to align: no speech needed
				o = outcome{kind: unchecked, reason: reasonSubtitleSparse}
			default:
				// No reference: against the speech in the audio.
				sp, err := r.speech(ctx, t.file)
				switch {
				case err != nil:
					if ctx.Err() != nil {
						return changed
					}
					r.audioFailed(t.file.ID, err)
					w.retryJob(ctx, r, t.file.ID, s.Language, "audio_failed")
					continue
				case sp == nil: // no audio
					o = outcome{kind: unchecked, reason: reasonNoSpeech}
				default:
					o = w.sync.syncAudio(sp, cues)
				}
			}
		}
		apply := w.applyCheck
		if s.Kind == "download" {
			apply = func(ctx context.Context, t target, s subs.Subtitle, o outcome, _ int64) error {
				return w.applyDownloadCheck(ctx, r, t, s, o)
			}
		}
		if err := apply(ctx, t, s, o, mtime); err != nil {
			w.log.Warn("subtitle check failed", "file", t.file.ID, "subtitle", s.ID, "err", err)
			continue
		}
		changed = true
		r.stats.Checked++
		switch o.kind {
		case corrected:
			r.stats.Corrected++
		case noMatch:
			r.stats.OutOfSync++
		}
	}
	return changed
}

// applyDownloadCheck records the outcome of aligning a download (a file
// Yomi wrote) again: in sync as it is, rewritten corrected, or ruled out
// (deleted, its candidate not tried again, the next one fetched now). One
// the check cannot judge stays unchecked.
func (w *Worker) applyDownloadCheck(ctx context.Context, r *runState, t target, s subs.Subtitle, o outcome) error {
	now := w.now().Unix()
	switch o.kind {
	case corrected:
		return w.rewriteDownload(ctx, s.ID, srtBytes(o.cues), o.correction, o.score, now)
	case noMatch:
		k := jobKey{t.file.ID, s.Language}
		j := r.jobs[k]
		if j == nil {
			j = &job{fileID: t.file.ID, language: s.Language}
			r.jobs[k] = j
		}
		if s.Provider != "" {
			j.reject(subprovider.RejectKey(s.Provider, s.ProviderRef))
		}
		j.result, j.nextTry = "no_match", 0
		if err := w.saveJob(ctx, j); err != nil {
			return err
		}
		return w.deleteOwn(ctx, s.ID)
	}
	var score *float64
	status := "unchecked"
	if o.kind == inSync {
		status, score = "in_sync", &o.score
	}
	_, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = ?, correction = ?, score = ?, checked_mtime = ?, check_note = ?
		WHERE id = ? AND status = 'unchecked'`, status, o.correction, score, now, checkNote(o), s.ID)
	return err
}

// checkNote is why a check left a subtitle unchecked (outcome.reason:
// no_reference, no_speech, reference_sparse, subtitle_sparse,
// audio_inconclusive, error); "" when it decided.
func checkNote(o outcome) string {
	if o.kind != unchecked {
		return ""
	}
	return o.reason
}

// applyCheck records the outcome of checking sidecar s. The sidecar itself
// is never modified; a correction goes to a copy in Yomi's folder.
func (w *Worker) applyCheck(ctx context.Context, t target, s subs.Subtitle, o outcome, mtime int64) error {
	if err := w.deleteCopies(ctx, s.ID); err != nil {
		return err
	}
	status := map[outcomeKind]string{inSync: "in_sync", corrected: "corrected", noMatch: "out_of_sync", unchecked: "unchecked"}[o.kind]
	var score *float64
	if o.kind != unchecked {
		score = &o.score
	}
	var copyID int64
	if o.kind == corrected {
		r := record{fileID: t.file.ID, kind: "corrected", language: s.Language, originID: s.ID, status: "in_sync",
			correction: o.correction, score: score, checked: mtime,
			path: filepath.Join(w.subtitleDir(t.file.ID), fmt.Sprintf("%s.corrected-%d.srt", s.Language, s.ID))}
		var err error
		if copyID, err = w.storeOwn(ctx, r, srtBytes(o.cues)); err != nil {
			return err // the sidecar stays unchecked: tried again next run
		}
	}
	// Only while it is still unchecked: a Reject meanwhile wins.
	res, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = ?, correction = ?, score = ?, checked_mtime = ?, check_note = ?
		WHERE id = ? AND status = 'unchecked'`, status, o.correction, score, mtime, checkNote(o), s.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 && copyID != 0 {
		return w.deleteOwn(ctx, copyID)
	}
	return nil
}

// rewriteDownload replaces the file of download id in place with its
// corrected version and records that, all in one transaction on the
// writer: only while the row still exists, is unchecked and its file is
// still Yomi's unchanged one. A Reject meanwhile (it runs on the same
// writer) wins: the new file is dropped. Otherwise the row keeps its id.
func (w *Worker) rewriteDownload(ctx context.Context, id int64, data []byte, correction string, score float64, now int64) error {
	var path, fp, status string
	if err := w.db.QueryRowContext(ctx, `SELECT path, fingerprint, status FROM subtitles WHERE id = ?`, id).Scan(&path, &fp, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil // rejected meanwhile
		}
		return err
	}
	tmp, err := writeTemp(filepath.Dir(path), data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // no-op after rename
	newFP := fingerprint(tmp)
	return w.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT path, fingerprint, status FROM subtitles WHERE id = ?`, id).Scan(&path, &fp, &status)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && status != "unchecked") {
			return nil // rejected (or decided) meanwhile: the new file goes
		}
		if err != nil {
			return err
		}
		if !ours(path, fp) {
			return nil // someone else's now: the next cleanup demotes it
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE subtitles SET status = 'in_sync', correction = ?, score = ?, checked_mtime = ?, check_note = '',
			fingerprint = ? WHERE id = ?`, correction, score, now, newFP, id)
		return err
	})
}
