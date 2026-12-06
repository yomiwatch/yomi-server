package subworker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/subs"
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

// checkSidecars checks each sidecar of the played file in a wanted
// language once per file version (status unchecked and never checked):
// in sync, corrected (copy in Yomi's folder), out of sync, or unchecked
// without a reference. It reports whether anything changed.
func (w *Worker) checkSidecars(ctx context.Context, r *runState, t target, langs []string) bool {
	changed := false
	for _, s := range t.subs {
		if s.Kind != "sidecar" || s.Forced || s.Status != "unchecked" || s.CheckedMtime != 0 || !slices.Contains(langs, s.Language) {
			continue
		}
		if ctx.Err() != nil {
			return changed
		}
		fi, err := os.Stat(s.Path)
		if err != nil {
			continue // gone: the next scan removes it
		}
		mtime := fi.ModTime().Unix()
		j := r.jobs[jobKey{t.file.ID, s.Language}]
		if j != nil && j.result == "reference_failed" && j.nextTry > w.now().Unix() && !r.scoped {
			continue // backed off
		}
		ref, err := r.reference(ctx, t.file)
		if err != nil {
			if ctx.Err() != nil {
				return changed
			}
			r.referenceFailed(t.file.ID, err)
			if j == nil {
				j = &job{fileID: t.file.ID, language: s.Language}
				r.jobs[jobKey{t.file.ID, s.Language}] = j
			}
			j.result, j.lastTry, j.nextTry = "reference_failed", w.now().Unix(), w.now().Add(retryLater).Unix()
			if err := w.saveJob(ctx, j); err != nil {
				w.log.Warn("saving a subtitle job failed", "err", err)
			}
			continue
		}
		var o outcome
		if ref == nil {
			o = outcome{kind: unchecked, reason: "no_reference"}
		} else {
			raw, err := os.ReadFile(s.Path)
			if err != nil {
				w.log.Warn("subtitle check: reading a sidecar failed", "path", s.Path, "err", err)
				continue
			}
			cues, err := parseCues(subs.ToUTF8(raw), formatOf(s.Path))
			if err != nil {
				cues = nil
			}
			o = w.sync.sync(ref, cues)
		}
		if err := w.applyCheck(ctx, t, s, o, mtime); err != nil {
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
	res, err := w.db.ExecContext(ctx, `UPDATE subtitles SET status = ?, correction = ?, score = ?, checked_mtime = ?
		WHERE id = ? AND status = 'unchecked'`, status, o.correction, score, mtime, s.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 && copyID != 0 {
		return w.deleteOwn(ctx, copyID)
	}
	return nil
}
