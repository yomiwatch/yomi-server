package subworker

// Every use of internal/subsync goes through this file, so a change of its
// API is a few lines here.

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
	reasonNoReference     = "no_reference"     // no reference (and no audio check)
	reasonNoSpeech        = "no_speech"        // no reference, and too little speech in the audio
	// reasonAudioInconclusive: the subtitle does not clearly fit the audio.
	reasonAudioInconclusive = "audio_inconclusive"
)

// outcome is the result of syncing a subtitle against the reference.
type outcome struct {
	kind       outcomeKind
	cues       []cue   // corrected: the corrected cues
	correction string  // JSON (see correctionJSON); "" for unchecked
	score      float64 // in_sync, corrected, noMatch
	reason     string  // unchecked
}

// syncer aligns a subtitle against the reference of the same video, or
// against the speech in its audio when it has none.
type syncer interface {
	sync(ref, sub []cue) outcome
	// syncAudio never returns noMatch: audio only tells a clear fit.
	syncAudio(speech []subsync.Interval, sub []cue) outcome
}

// identityTol: a correction this small everywhere counts as in sync.
const identityTol = 100 * time.Millisecond

// audioIdentityTol is identityTol against the audio: speech detection is
// noisier, so a good file is not rewritten for a tiny shift.
const audioIdentityTol = 250 * time.Millisecond

// alignSyncer is the real syncer: subsync.Align and subsync.AlignAudio.
type alignSyncer struct {
	opts  subsync.Options
	audio subsync.AudioOptions
}

func newAlignSyncer() alignSyncer {
	return alignSyncer{opts: subsync.DefaultOptions(), audio: subsync.DefaultAudioOptions()}
}

func (s alignSyncer) syncAudio(speech []subsync.Interval, sub []cue) outcome {
	res, err := subsync.AlignAudio(speech, sub, s.audio)
	switch {
	case errors.Is(err, subsync.ErrSpeechTooSparse):
		return outcome{kind: unchecked, reason: reasonNoSpeech}
	case errors.Is(err, subsync.ErrSubtitleTooSparse):
		return outcome{kind: unchecked, reason: reasonSubtitleSparse}
	case errors.Is(err, subsync.ErrAudioInconclusive):
		return outcome{kind: unchecked, reason: reasonAudioInconclusive}
	case err != nil:
		return outcome{kind: unchecked, reason: "error"}
	}
	if res.IsIdentity(audioIdentityTol) {
		return outcome{kind: inSync, score: res.Score, correction: correctionJSONMethod(asIdentity(res), "audio")}
	}
	return outcome{kind: corrected, cues: res.Cues, score: res.Score, correction: correctionJSONMethod(res, "audio")}
}

func (s alignSyncer) sync(ref, sub []cue) outcome {
	res, err := subsync.Align(ref, sub, s.opts)
	switch {
	case errors.Is(err, subsync.ErrReferenceTooSparse):
		return outcome{kind: unchecked, reason: reasonReferenceSparse}
	case errors.Is(err, subsync.ErrSubtitleTooSparse):
		return outcome{kind: unchecked, reason: reasonSubtitleSparse}
	case errors.Is(err, subsync.ErrNoMatch):
		return outcome{kind: noMatch, score: res.Score, correction: correctionJSON(res)}
	case err != nil:
		return outcome{kind: unchecked, reason: "error"}
	}
	if res.IsIdentity(identityTol) {
		return outcome{kind: inSync, score: res.Score, correction: correctionJSON(asIdentity(res))}
	}
	return outcome{kind: corrected, cues: res.Cues, score: res.Score, correction: correctionJSON(res)}
}

// asIdentity is res as the file is used: as it is, so no offset (res is an
// identity: one segment, ratio 1).
func asIdentity(res subsync.Result) subsync.Result {
	res.Segments = []subsync.Segment{{From: res.Segments[0].From}}
	return res
}

// correctionJSON is the stored correction: {ratio, offsetMs (the first
// segment's), segments: [{fromMs, offsetMs}], dropped, score, worstWindow},
// plus "method":"audio" for a correction against the audio.
func correctionJSON(r subsync.Result) string { return correctionJSONMethod(r, "") }

// correctionJSONMethod is correctionJSON with method ("" leaves it out).
func correctionJSONMethod(r subsync.Result, method string) string {
	type seg struct {
		FromMs   int64 `json:"fromMs"`
		OffsetMs int64 `json:"offsetMs"`
	}
	c := struct {
		Method      string  `json:"method,omitempty"`
		Ratio       float64 `json:"ratio"`
		OffsetMs    int64   `json:"offsetMs"`
		Segments    []seg   `json:"segments"`
		Dropped     int     `json:"dropped"`
		Score       float64 `json:"score"`
		WorstWindow float64 `json:"worstWindow"`
	}{Method: method, Ratio: math.Round(r.Ratio*1e6) / 1e6, Segments: []seg{}, Dropped: r.Dropped,
		Score: math.Round(r.Score*1e4) / 1e4, WorstWindow: math.Round(r.WorstWindow*1e4) / 1e4}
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

// isNoCues: a file with content but no readable cue (broken or wrong format).
func isNoCues(err error) bool { return errors.Is(err, subsync.ErrNoCues) }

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
