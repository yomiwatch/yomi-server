package subworker

// Every use of internal/subsync goes through this file, so a change of its
// API (Result.IsIdentity, ErrReferenceTooSparse, ErrSubtitleTooSparse) is
// a few lines here.

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

// cue is one subtitle line with its display interval.
type cue = subsync.Cue

// outcomeKind is what a sync says about a subtitle.
type outcomeKind int

const (
	// inSync: no correction needed; the subtitle is used as it is.
	inSync outcomeKind = iota
	// corrected: the subtitle fits after a correction (outcome.cues).
	corrected
	// noMatch: the subtitle does not fit this video.
	noMatch
	// unchecked: the sync could not judge (reason says why).
	unchecked
)

// Reasons of an unchecked outcome.
const (
	reasonReferenceSparse = "reference_sparse" // the reference has too few cues
	reasonSubtitleSparse  = "subtitle_sparse"  // the subtitle has too few cues
)

// outcome is the result of syncing a subtitle against the reference.
type outcome struct {
	kind       outcomeKind
	cues       []cue   // corrected: the corrected cues
	correction string  // JSON (see correctionJSON); "" for unchecked
	score      float64 // in_sync, corrected, noMatch
	reason     string  // unchecked
}

// syncer aligns a subtitle against the reference of the same video.
type syncer interface {
	sync(ref, sub []cue) outcome
}

// identityTol: a correction this small everywhere counts as in sync.
const identityTol = 100 * time.Millisecond

// minCues mirrors subsync's minimum; it tells which side was too sparse
// while subsync reports one error for both.
const minCues = 10

// alignSyncer is the real syncer: subsync.Align.
type alignSyncer struct{ opts subsync.Options }

func newAlignSyncer() alignSyncer { return alignSyncer{opts: subsync.DefaultOptions()} }

func (s alignSyncer) sync(ref, sub []cue) outcome {
	res, err := subsync.Align(ref, sub, s.opts)
	switch {
	case errors.Is(err, subsync.ErrTooFewCues):
		if len(sub) < minCues {
			return outcome{kind: unchecked, reason: reasonSubtitleSparse}
		}
		return outcome{kind: unchecked, reason: reasonReferenceSparse}
	case errors.Is(err, subsync.ErrNoMatch):
		return outcome{kind: noMatch, score: res.Score, correction: correctionJSON(res)}
	case err != nil:
		return outcome{kind: unchecked, reason: "error"}
	}
	o := outcome{score: res.Score, correction: correctionJSON(res)}
	if isIdentity(res, identityTol) {
		o.kind = inSync
		return o
	}
	o.kind, o.cues = corrected, res.Cues
	return o
}

// isIdentity approximates subsync's Result.IsIdentity: no ratio, no cue
// dropped and every segment's offset within tol.
func isIdentity(r subsync.Result, tol time.Duration) bool {
	if math.Abs(r.Ratio-1) > 1e-6 || r.Dropped > 0 {
		return false
	}
	for _, s := range r.Segments {
		if s.Offset > tol || s.Offset < -tol {
			return false
		}
	}
	return true
}

// correctionJSON is the stored correction: {ratio, offsetMs (the first
// segment's), segments: [{fromMs, offsetMs}], dropped}.
func correctionJSON(r subsync.Result) string {
	type seg struct {
		FromMs   int64 `json:"fromMs"`
		OffsetMs int64 `json:"offsetMs"`
	}
	c := struct {
		Ratio    float64 `json:"ratio"`
		OffsetMs int64   `json:"offsetMs"`
		Segments []seg   `json:"segments"`
		Dropped  int     `json:"dropped"`
	}{Ratio: math.Round(r.Ratio*1e6) / 1e6, Segments: []seg{}, Dropped: r.Dropped}
	for i, s := range r.Segments {
		if i == 0 {
			c.OffsetMs = s.Offset.Milliseconds()
		}
		c.Segments = append(c.Segments, seg{s.From.Milliseconds(), s.Offset.Milliseconds()})
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// sniffFormat guesses the format of a subtitle file's text.
func sniffFormat(b []byte) string {
	t := strings.TrimSpace(strings.TrimPrefix(string(b[:min(len(b), 4096)]), "\ufeff"))
	switch {
	case strings.HasPrefix(t, "WEBVTT"):
		return "vtt"
	case strings.Contains(t, "[Script Info]") || strings.Contains(t, "[Events]"):
		return "ass"
	}
	return "srt"
}

// formatOf is the subsync format of a subtitle file name's extension.
func formatOf(path string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(path), ".vtt"):
		return "vtt"
	case strings.HasSuffix(strings.ToLower(path), ".ass"), strings.HasSuffix(strings.ToLower(path), ".ssa"):
		return "ass"
	}
	return "srt"
}

// parseCues reads subtitle text (UTF-8) in the given format.
func parseCues(b []byte, format string) ([]cue, error) {
	return subsync.Parse(bytes.NewReader(b), format)
}

// srtBytes writes cues as SRT.
func srtBytes(cues []cue) []byte {
	var buf bytes.Buffer
	_ = subsync.WriteSRT(&buf, cues)
	return buf.Bytes()
}
