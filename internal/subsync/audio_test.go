package subsync

import (
	"errors"
	"math"
	"math/rand/v2"
	"sort"
	"testing"
	"time"
)

const episode = 45 * 60.0

// speechFrom is what a speech detector finds for the dialogue of ref: each
// cue's interval starting 0.1 s later and ending 0.2 s earlier (cues appear
// just before the line and linger after it: the medians measured with
// internal/speech on 40 real videos' in-sync embedded tracks were +0.09 s and
// −0.19 s), cut into 2–3 bursts when longer than 3 s, 10% of the bursts
// missed, and every boundary jittered by up to ±0.15 s.
func speechFrom(ref []Cue, seed uint64) []Interval {
	r := rand.New(rand.NewPCG(seed, 23))
	jit := func() float64 { return (r.Float64()*2 - 1) * 0.15 }
	var out []Interval
	for _, c := range ref {
		s, e := c.Start.Seconds()+0.1, c.End.Seconds()-0.2
		e = math.Max(e, s+0.3)
		parts := 1
		if e-s > 3 {
			parts = 2 + r.IntN(2)
		}
		step := (e - s) / float64(parts)
		for p := range parts {
			ps, pe := s+float64(p)*step, s+float64(p+1)*step
			if p > 0 {
				ps += 0.15
			}
			if p < parts-1 {
				pe -= 0.15
			}
			if r.Float64() < 0.1 {
				continue
			}
			ps, pe = ps+jit(), pe+jit()
			if pe > ps {
				out = append(out, Interval{sec(ps), sec(pe)})
			}
		}
	}
	return out
}

// withNoise adds random bursts of 0.5–3 s covering share of dur, as a
// detector produces on effects and background noise.
func withNoise(speech []Interval, share, dur float64, seed uint64) []Interval {
	r := rand.New(rand.NewPCG(seed, 29))
	out := append([]Interval(nil), speech...)
	for total := 0.0; total < share*dur; {
		d := 0.5 + r.Float64()*2.5
		s := r.Float64() * (dur - d)
		out = append(out, Interval{sec(s), sec(s + d)})
		total += d
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// transform maps every cue time t to k·t + d.
func transform(cs []Cue, k, d float64) []Cue {
	out := make([]Cue, len(cs))
	for i, c := range cs {
		out[i] = Cue{sec(c.Start.Seconds()*k + d), sec(c.End.Seconds()*k + d), c.Text}
	}
	return out
}

// alignAudioLog runs AlignAudioChecks and logs the measures the thresholds act on.
func alignAudioLog(t *testing.T, speech []Interval, sub []Cue) (Result, error) {
	t.Helper()
	res, ch, err := AlignAudioChecks(speech, sub, AudioOptions{})
	off := time.Duration(0)
	if len(res.Segments) > 0 {
		off = res.Segments[0].Offset
	}
	t.Logf("err %v ratio %.6f offset %v score %.3f worst %.3f dropped %d", err, res.Ratio, off, res.Score, res.WorstWindow, res.Dropped)
	t.Logf("peak %.3f agreement %.3f", ch.Peak, ch.Agreement)
	return res, err
}

func TestAlignAudioInSync(t *testing.T) {
	for seed := uint64(40); seed < 50; seed++ {
		ref := genReference(seed, episode)
		res, err := alignAudioLog(t, speechFrom(ref, 1), ref)
		if err != nil {
			t.Errorf("seed %d: AlignAudio: %v", seed, err)
			continue
		}
		if !res.IsIdentity(300 * time.Millisecond) {
			t.Errorf("seed %d: not identity: ratio %v segments %+v dropped %d", seed, res.Ratio, res.Segments, res.Dropped)
		}
	}
}

// oneOffset fails unless res has exactly one segment, and returns its offset.
func oneOffset(t *testing.T, res Result) time.Duration {
	t.Helper()
	if len(res.Segments) != 1 {
		t.Fatalf("segments = %+v, want one", res.Segments)
	}
	return res.Segments[0].Offset
}

func TestAlignAudioOffset(t *testing.T) {
	ref := genReference(41, episode)
	res, err := alignAudioLog(t, speechFrom(ref, 2), transform(ref, 1, 4.2))
	if err != nil {
		t.Fatalf("AlignAudio: %v", err)
	}
	if res.Ratio != 1 {
		t.Errorf("ratio = %v, want 1", res.Ratio)
	}
	if off := oneOffset(t, res); (off + sec(4.2)).Abs() >= 250*time.Millisecond {
		t.Errorf("offset = %v, want -4.2s", off)
	}
}

func TestAlignAudioRatio(t *testing.T) {
	ref := genReference(42, episode)
	// Timed for 25 fps: t·25/23.976, then 1.5 s early. The fix is
	// t·ntsc/25 + 1.5·ntsc/25.
	sub := transform(ref, 25/ntsc, -1.5)
	res, err := alignAudioLog(t, speechFrom(ref, 3), sub)
	if err != nil {
		t.Fatalf("AlignAudio: %v", err)
	}
	if res.Ratio != ntsc/25 {
		t.Errorf("ratio = %v, want %v", res.Ratio, ntsc/25)
	}
	if off := oneOffset(t, res); (off - sec(1.5*ntsc/25)).Abs() >= 250*time.Millisecond {
		t.Errorf("offset = %v, want %.3fs", off, 1.5*ntsc/25)
	}
}

func TestAlignAudioWrongSubtitle(t *testing.T) {
	speech := speechFrom(genReference(43, episode), 4)
	for seed := range uint64(5) {
		_, err := alignAudioLog(t, speech, genDense(300+seed, episode))
		if !errors.Is(err, ErrAudioInconclusive) {
			t.Errorf("seed %d: err = %v, want ErrAudioInconclusive", seed, err)
		}
	}
}

func TestAlignAudioMusicNoise(t *testing.T) {
	ref := genReference(44, episode)
	sub := transform(ref, 1, 4.2)
	speech := speechFrom(ref, 5)
	speech = append(speech, Interval{sec(1200), sec(1440)}) // 4 minutes of music
	res, err := alignAudioLog(t, withNoise(speech, 0.1, episode, 6), sub)
	if err != nil {
		t.Fatalf("10%% noise: %v", err)
	}
	if off := oneOffset(t, res); (off + sec(4.2)).Abs() >= 250*time.Millisecond {
		t.Errorf("10%% noise: offset = %v, want -4.2s", off)
	}
	// Noise that has nothing to do with the subtitle raises its share on
	// speech at the fit and at the null shifts alike, so the chance-corrected
	// Score stays; the fit stays right too. It is not rejected.
	res, err = alignAudioLog(t, withNoise(speech, 0.4, episode, 7), sub)
	if off := oneOffset(t, res); (off + sec(4.2)).Abs() >= 250*time.Millisecond {
		t.Errorf("40%% noise: offset = %v (err %v), want -4.2s", off, err)
	}
}

func TestAlignAudioSparse(t *testing.T) {
	ref := genReference(45, episode)
	speech := speechFrom(ref, 8)
	if _, err := AlignAudio(speech, ref[:100], AudioOptions{}); !errors.Is(err, ErrSubtitleTooSparse) {
		t.Errorf("100 cues: err = %v, want ErrSubtitleTooSparse", err)
	}
	var short []Interval
	total := time.Duration(0)
	for _, s := range speech {
		if total+s.End-s.Start > 30*time.Second {
			break
		}
		short = append(short, s)
		total += s.End - s.Start
	}
	if _, err := AlignAudio(short, ref, AudioOptions{}); !errors.Is(err, ErrSpeechTooSparse) {
		t.Errorf("30 s of speech: err = %v, want ErrSpeechTooSparse", err)
	}
}

func TestSoundOnly(t *testing.T) {
	for text, want := range map[string]bool{
		"[door slams]":          true,
		"(laughs)\n[music]":     true,
		"♪ la la la ♪":          true,
		"<i>[sighs]</i>":        true,
		"":                      true,
		"Hello there.":          false,
		"[Anna] Where are you?": false,
		"(whispering) Go.":      false,
		"#1 on the list.":       false,
		// Lyrics marked with * or # instead of ♪.
		"* They say we're young*":               true,
		"* And we don't know,\nwon't find out*": true,
		"# Happy birthday to you #":             true,
		"<i>* *</i>":                            true,
		"It's 5 * 3.":                           false,
	} {
		if got := soundOnly(text); got != want {
			t.Errorf("soundOnly(%q) = %v, want %v", text, got, want)
		}
	}
}

// A subtitle of which only a head or tail is in sync is inconclusive, not
// fitted to its larger part.
func TestAlignAudioPartial(t *testing.T) {
	for seed := uint64(60); seed < 66; seed++ {
		ref := genReference(seed, episode)
		speech := speechFrom(ref, seed)
		for _, share := range []float64{0.3, 0.5, 0.7} {
			sub := append([]Cue(nil), ref...)
			for i := int(share * float64(len(sub))); i < len(sub); i++ {
				sub[i].Start += 6 * time.Second
				sub[i].End += 6 * time.Second
			}
			if _, err := alignAudioLog(t, speech, sub); !errors.Is(err, ErrAudioInconclusive) {
				t.Errorf("seed %d, shifted from %.0f%%: err = %v, want ErrAudioInconclusive", seed, 100*share, err)
			}
		}
	}
}

// A subtitle that the fit hardly improves (50 ms off) is left as it is.
func TestAlignAudioNearlyInSync(t *testing.T) {
	for seed := uint64(70); seed < 76; seed++ {
		ref := genReference(seed, episode)
		res, err := alignAudioLog(t, speechFrom(ref, seed), transform(ref, 1, 0.05))
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if res.Ratio != 1 || oneOffset(t, res) != 0 {
			t.Errorf("seed %d: ratio %v offset %v, want the subtitle as it is", seed, res.Ratio, res.Segments[0].Offset)
		}
	}
}
