package subworker

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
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
		Ratio    float64 `json:"ratio"`
		OffsetMs int64   `json:"offsetMs"`
		Segments []struct {
			FromMs, OffsetMs int64
		} `json:"segments"`
	}
	if err := json.Unmarshal([]byte(o.correction), &c); err != nil {
		t.Fatal(err)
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
	if o := s.sync(ref, shift(ref[:5], 0)); o.kind != unchecked || o.reason != reasonSubtitleSparse {
		t.Errorf("sparse subtitle: %+v", o)
	}
	if o := s.sync(ref[:5], shift(ref, 0)); o.kind != unchecked || o.reason != reasonReferenceSparse {
		t.Errorf("sparse reference: %+v", o)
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
