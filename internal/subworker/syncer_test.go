package subworker

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

// genCues makes n cues with irregular durations and gaps, the way speech
// is spread over a film.
func genCues(seed uint64, n int, word string) []cue {
	r := rand.New(rand.NewPCG(seed, 7))
	var out []cue
	at := 5 * time.Second
	for i := 0; i < n; i++ {
		d := time.Duration(800+r.IntN(3200)) * time.Millisecond
		out = append(out, cue{Start: at, End: at + d, Text: fmt.Sprintf("%s %d?", word, i)})
		at += d + time.Duration(300+r.IntN(6000))*time.Millisecond
	}
	return out
}

func shift(cs []cue, d time.Duration) []cue {
	out := make([]cue, len(cs))
	for i, c := range cs {
		out[i] = cue{Start: c.Start + d, End: c.End + d, Text: "Zin " + c.Text}
	}
	return out
}

func TestAlignSyncerOutcomes(t *testing.T) {
	s := newAlignSyncer()
	ref := genCues(1, 300, "Line")

	if o := s.sync(ref, shift(ref, 0)); o.kind != inSync || o.score <= 0 {
		t.Errorf("same timing: %+v", o.kind)
	}

	o := s.sync(ref, shift(ref, -2400*time.Millisecond))
	if o.kind != corrected || len(o.cues) == 0 {
		t.Fatalf("shifted: kind %v", o.kind)
	}
	var c struct {
		Ratio       float64 `json:"ratio"`
		OffsetMs    int64   `json:"offsetMs"`
		Score       float64 `json:"score"`
		WorstWindow float64 `json:"worstWindow"`
		Segments    []struct {
			FromMs, OffsetMs int64
		} `json:"segments"`
	}
	if err := json.Unmarshal([]byte(o.correction), &c); err != nil {
		t.Fatal(err)
	}
	if c.Score <= 0 || c.WorstWindow <= 0 || c.Score != float64(int(o.score*1e4+0.5))/1e4 {
		t.Errorf("score in correction %s (score %v)", o.correction, o.score)
	}
	if c.Ratio != 1 || c.OffsetMs < 2320 || c.OffsetMs > 2480 || len(c.Segments) != 1 {
		t.Errorf("correction %s", o.correction)
	}
	if d := o.cues[0].Start - ref[0].Start; d < -80*time.Millisecond || d > 80*time.Millisecond {
		t.Errorf("first corrected cue off by %v", d)
	}

	if o := s.sync(ref, genCues(99, 300, "Other")); o.kind != noMatch {
		t.Errorf("another film: %v", o.kind)
	}
	// Judged only from 150 cues on, and from 0.3x the other side.
	if o := s.sync(ref, shift(ref[:140], 0)); o.kind != unchecked || o.reason != reasonSubtitleSparse {
		t.Errorf("sparse subtitle: %+v", o)
	}
	if o := s.sync(ref[:60], shift(ref[:250], 0)); o.kind != unchecked || o.reason != reasonReferenceSparse {
		t.Errorf("sparse reference: %+v", o)
	}
	if o := s.sync(ref[:160], shift(ref[:160], 0)); o.kind != inSync {
		t.Errorf("160 cues: %v", o.kind)
	}
}

func TestSniffFormat(t *testing.T) {
	for in, want := range map[string]string{
		"WEBVTT\n\n00:01.000 --> 00:02.000\nx":  "vtt",
		"\ufeffWEBVTT\n":                        "vtt",
		"[Script Info]\nTitle: x\n[Events]\n":   "ass",
		"1\n00:00:01,000 --> 00:00:02,000\nx\n": "srt",
	} {
		if got := sniffFormat([]byte(in)); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

// speechOf is the speech of cues: their intervals.
func speechOf(cs []cue) []subsync.Interval {
	out := make([]subsync.Interval, len(cs))
	for i, c := range cs {
		out[i] = subsync.Interval{Start: c.Start, End: c.End}
	}
	return out
}

func TestAlignSyncerAudioOutcomes(t *testing.T) {
	s := newAlignSyncer()
	ref := genCues(1, 300, "Line")
	speech := speechOf(ref)

	o := s.syncAudio(speech, shift(ref, 0))
	if o.kind != inSync || !strings.Contains(o.correction, `"method":"audio"`) {
		t.Errorf("same timing: %v %s", o.kind, o.correction)
	}
	o = s.syncAudio(speech, shift(ref, -3*time.Second))
	if o.kind != corrected || len(o.cues) == 0 || !strings.Contains(o.correction, `"method":"audio"`) {
		t.Errorf("shifted: %v %s", o.kind, o.correction)
	}
	// Never no match: another film is inconclusive.
	if o := s.syncAudio(speech, genCues(99, 300, "Other")); o.kind != unchecked || o.reason != reasonAudioInconclusive {
		t.Errorf("another film: %+v", o)
	}
	if o := s.syncAudio(speech[:5], shift(ref, 0)); o.kind != unchecked || o.reason != "no_speech" {
		t.Errorf("little speech: %+v", o)
	}
	if o := s.syncAudio(speech, shift(ref[:100], 0)); o.kind != unchecked || o.reason != reasonSubtitleSparse {
		t.Errorf("sparse subtitle: %+v", o)
	}
	// The reference path's correction has no method.
	if o := s.sync(ref, shift(ref, 0)); strings.Contains(o.correction, "method") {
		t.Errorf("reference correction %s", o.correction)
	}
}

// A result treated as in sync (file left as is) stores no offset: the
// admin would otherwise show a shift for a file that was not changed.
func TestIdentityStoresZeroOffset(t *testing.T) {
	s := newAlignSyncer()
	ref := genCues(1, 300, "Line")
	type corr struct {
		OffsetMs int64 `json:"offsetMs"`
		Segments []struct {
			FromMs, OffsetMs int64
		} `json:"segments"`
	}
	for name, o := range map[string]outcome{
		"audio":     s.syncAudio(speechOf(ref), shift(ref, -240*time.Millisecond)),
		"reference": s.sync(ref, shift(ref, -80*time.Millisecond)),
	} {
		if o.kind != inSync {
			t.Errorf("%s: kind %v", name, o.kind)
			continue
		}
		var c corr
		if err := json.Unmarshal([]byte(o.correction), &c); err != nil {
			t.Fatal(err)
		}
		if c.OffsetMs != 0 || len(c.Segments) != 1 || c.Segments[0].OffsetMs != 0 {
			t.Errorf("%s: correction %s", name, o.correction)
		}
	}
}
