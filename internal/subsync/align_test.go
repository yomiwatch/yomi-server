package subsync

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"
)

const tolerance = 80 * time.Millisecond

type want struct {
	ratio   float64
	offsets []float64 // seconds, per segment
}

// check aligns the release of gs against ref and verifies the recovered
// correction: every kept cue's start maps to where it belongs within 80 ms,
// extra-scene cues are dropped and real cues are kept.
func check(t *testing.T, ref []Cue, gs []gcue, ratio, offset float64, w want) Result {
	t.Helper()
	sub := release(gs, ratio, offset)
	res, keep, err := align(ref, sub, Options{})
	if err != nil {
		t.Fatalf("align: %v (score %.3f)", err, res.Score)
	}
	if math.Abs(res.Ratio-w.ratio) > 1e-5 {
		t.Errorf("ratio = %.6f, want %.6f", res.Ratio, w.ratio)
	}
	if len(res.Segments) != len(w.offsets) {
		t.Errorf("segments = %+v, want offsets %v", res.Segments, w.offsets)
	} else {
		for i, s := range res.Segments {
			if d := s.Offset - sec(w.offsets[i]); d.Abs() > tolerance {
				t.Errorf("segment %d offset = %v, want %.3fs", i, s.Offset, w.offsets[i])
			}
		}
	}
	var bad, extra, extraKept, lost int
	for i, g := range gs {
		if g.extra {
			extra++
			if keep[i] {
				extraKept++
			}
			continue
		}
		if !keep[i] {
			lost++
			continue
		}
		if d := res.mapTime(sub[i].Start) - sec(g.want); d.Abs() > tolerance {
			bad++
			if bad <= 3 {
				t.Logf("cue %d at %v maps to %v, want %v", i, sub[i].Start, res.mapTime(sub[i].Start), sec(g.want))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d cues off by more than %v", bad, len(gs), tolerance)
	}
	if lost > len(gs)/100 {
		t.Errorf("%d real cues dropped", lost)
	}
	if extraKept > extra/5 {
		t.Errorf("%d of %d extra-scene cues kept", extraKept, extra)
	}
	if res.Dropped != len(gs)-len(res.Cues) {
		t.Errorf("Dropped = %d, but %d of %d cues returned", res.Dropped, len(res.Cues), len(gs))
	}
	if res.Score < 0.8 || res.WorstWindow < 0.4 {
		t.Errorf("score = %.3f, worst window %.3f", res.Score, res.WorstWindow)
	}
	t.Logf("ratio %.6f segments %+v score %.3f worst %.3f dropped %d (extra %d)", res.Ratio, res.Segments, res.Score, res.WorstWindow, res.Dropped, extra)
	return res
}

const film = 7200.0

func TestAlignOffsetOnly(t *testing.T) {
	ref := genReference(1, film)
	gs := translateCues(2, ref, cleanTrans)
	check(t, ref, gs, 1, 2.4, want{1, []float64{2.4}})
	check(t, ref, gs, 1, -1.35, want{1, []float64{-1.35}})
}

func TestAlignEpisode(t *testing.T) {
	ref := genReference(3, 22*60)
	gs := translateCues(4, ref, cleanTrans)
	check(t, ref, gs, 1, -0.6, want{1, []float64{-0.6}})
}

func TestAlignDrift(t *testing.T) {
	ref := genReference(5, film)
	gs := translateCues(6, ref, cleanTrans)
	r := 25 / ntsc
	check(t, ref, gs, r, 0, want{r, []float64{0}})
	check(t, ref, gs, 1/r, 0, want{1 / r, []float64{0}})
}

func TestAlignDriftAndOffset(t *testing.T) {
	ref := genReference(7, film)
	gs := translateCues(8, ref, cleanTrans)
	r := ntsc / 25
	check(t, ref, gs, r, -7.3, want{r, []float64{-7.3}})
	r = 24 / ntsc
	check(t, ref, gs, r, 3.1, want{r, []float64{3.1}})
}

func TestAlignOneJump(t *testing.T) {
	ref := genReference(9, film)
	gs := cutFromRelease(translateCues(10, ref, cleanTrans), 3000, 45)
	res := check(t, ref, gs, 1, 1.2, want{1, []float64{1.2, 46.2}})
	// The jump sits between the last cue before the cut and the first after.
	var before, after float64
	for _, g := range gs {
		if g.us < 3000 {
			before = g.us
		} else if after == 0 {
			after = g.us
		}
	}
	if len(res.Segments) == 2 {
		if from := res.Segments[1].From.Seconds() + 1.2; from <= before || from > after+0.01 {
			t.Errorf("jump at %v, want between %.1fs and %.1fs", res.Segments[1].From, before-1.2, after-1.2)
		}
	}
}

func TestAlignTwoJumpsWithDrift(t *testing.T) {
	ref := genReference(11, film)
	gs := translateCues(12, ref, cleanTrans)
	gs = cutFromRelease(gs, 5000, 12)
	gs = cutFromRelease(gs, 2000, 30)
	r := 25 / ntsc
	check(t, ref, gs, r, -2, want{r, []float64{-2, 28, 40}})
}

// A subtitle made for a version without the short gaps at the ad breaks of
// this one: a staircase of 2 s jumps every 8 minutes, which looks like drift
// from afar. Each step must be found, with ratio 1.
func TestAlignAdBreakStaircase(t *testing.T) {
	ref := genReference(40, 57*60)
	gs := translateCues(41, ref, cleanTrans)
	for at := 6 * 480.0; at >= 480; at -= 480 {
		gs = cutFromRelease(gs, at, 2)
	}
	check(t, ref, gs, 1, -6, want{1, []float64{-6, -4, -2, 0, 2, 4, 6}})
}

func TestAlignCutScene(t *testing.T) {
	ref := genReference(13, film)
	gs := addToRelease(14, translateCues(14, ref, cleanTrans), 3500, 60, 15)
	check(t, ref, gs, 1, 0.8, want{1, []float64{0.8, -59.2}})
}

func TestAlignNoisy(t *testing.T) {
	ref := genReference(15, film)
	noisy := transOpts{jitter: 0.15, merge: 0.12, split: 0.12, omit: 0.06, add: 0.04}
	gs := translateCues(16, ref, noisy)
	r := ntsc / 25
	check(t, ref, gs, r, 4.5, want{r, []float64{4.5}})
}

func TestAlignOddDrift(t *testing.T) {
	// A drift that is no frame-rate change (3 s over the film): a free fit.
	ref := genReference(30, film)
	gs := translateCues(31, ref, transOpts{jitter: 0.1, merge: 0.08, split: 0.08, omit: 0.04, add: 0.02})
	check(t, ref, gs, 1.0004, -0.9, want{1.0004, []float64{-0.9}})
}

func TestAlignSmallJump(t *testing.T) {
	ref := genReference(32, film)
	gs := cutFromRelease(translateCues(33, ref, cleanTrans), 4100, 3)
	check(t, ref, gs, 1, 0, want{1, []float64{0, 3}})
}

func TestAlignWrongSubtitle(t *testing.T) {
	ref := genReference(17, film)
	for seed := range uint64(6) {
		other := genReference(100+seed, film*(0.7+0.1*float64(seed)))
		sub := release(translateCues(200+seed, other, cleanTrans), 1, float64(seed))
		res, err := Align(ref, sub, Options{})
		if !errors.Is(err, ErrNoMatch) {
			t.Errorf("seed %d: err = %v, want ErrNoMatch (score %.3f)", seed, err, res.Score)
		}
		t.Logf("unrelated subtitle: score %.3f segments %d", res.Score, len(res.Segments))
	}
}

func TestAlignScoreThreshold(t *testing.T) {
	ref := genReference(20, film)
	sub := release(translateCues(21, ref, cleanTrans), 1, 1)
	res, err := Align(ref, sub, Options{MinScore: 0.999})
	if !errors.Is(err, ErrNoMatch) {
		t.Fatalf("err = %v, want ErrNoMatch", err)
	}
	if res.Score < 0.8 || len(res.Cues) == 0 {
		t.Errorf("rejected result still carries its correction: %+v", res.Score)
	}
}

func TestAlignMaxSegmentsOne(t *testing.T) {
	ref := genReference(22, film)
	gs := cutFromRelease(translateCues(23, ref, cleanTrans), 3600, 20)
	res, _ := Align(ref, release(gs, 1, 0), Options{MaxSegments: 1, MinScore: 0.01})
	if len(res.Segments) != 1 {
		t.Errorf("segments = %+v", res.Segments)
	}
}

func TestAlignSparse(t *testing.T) {
	ref := genReference(24, film)
	sub := release(translateCues(25, ref, cleanTrans), 1, 3)
	cases := []struct {
		name     string
		ref, sub []Cue
		want     error
	}{
		{"empty reference", nil, sub, ErrReferenceTooSparse},
		{"empty subtitle", ref, nil, ErrSubtitleTooSparse},
		{"forced reference", sparse(ref, 0.03, 1), sub, ErrReferenceTooSparse},
		{"forced subtitle, right film", ref, sparse(sub, 15.0/float64(len(sub)), 2), ErrSubtitleTooSparse},
		{"forced subtitle, other film", ref, sparse(genReference(26, film), 15.0/1500, 3), ErrSubtitleTooSparse},
		{"29 cues", ref[:29], ref[:29], ErrReferenceTooSparse},
	}
	for _, c := range cases {
		if _, err := Align(c.ref, c.sub, Options{}); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

// Subtitles that are right for part of the film only must not pass.
func TestAlignPartlyWrong(t *testing.T) {
	ref := genReference(80, film)
	sub := release(translateCues(81, ref, cleanTrans), 1, 0)
	other := release(translateCues(83, genReference(82, film), cleanTrans), 1, 0)
	for _, share := range []float64{0.5, 0.4} {
		res, err := Align(ref, splice(sub, other, share*film), Options{})
		if !errors.Is(err, ErrNoMatch) {
			t.Errorf("%.0f%% from another film: err = %v (score %.3f worst %.3f)", 100*(1-share), err, res.Score, res.WorstWindow)
		}
		t.Logf("%.0f%% other film: score %.3f worst window %.3f", 100*(1-share), res.Score, res.WorstWindow)
	}
	for _, shift := range []float64{150, 300, 1000} {
		res, err := Align(ref, shiftAfter(sub, film/2, shift), Options{})
		if !errors.Is(err, ErrNoMatch) {
			t.Errorf("second half %vs off: err = %v (score %.3f worst %.3f)", shift, err, res.Score, res.WorstWindow)
		}
		t.Logf("second half %vs off: score %.3f worst window %.3f", shift, res.Score, res.WorstWindow)
	}
}

// Another title with the same rhythm (sitcom episodes, shorts) must score
// near chance, not just below a raw overlap threshold.
func TestAlignOtherTitleSameRhythm(t *testing.T) {
	for seed := range uint64(8) {
		for _, d := range []float64{22 * 60, 450, 3 * 60} {
			ref := genDense(500+seed, d)
			sub := release(translateCues(700+seed, genDense(600+seed, d), cleanTrans), 1, 0)
			res, err := Align(ref, sub, Options{})
			wantErr := ErrNoMatch
			if len(sub) < minSubCues {
				wantErr = ErrSubtitleTooSparse
			}
			if d == 450 && (len(sub) < minSubCues || len(sub) > 200) {
				t.Fatalf("%vs clip has %d cues; meant to sit just above %d", d, len(sub), minSubCues)
			}
			if !errors.Is(err, wantErr) {
				t.Errorf("dense %vs, seed %d: err = %v, want %v (score %.3f, %d cues)", d, seed, err, wantErr, res.Score, len(sub))
			}
			t.Logf("dense other title %4.0fs: score %.3f", d, res.Score)
		}
	}
}

func TestAlignDenseCorrect(t *testing.T) {
	ref := genDense(130, 22*60)
	gs := translateCues(131, ref, cleanTrans)
	check(t, ref, gs, 1, 1.5, want{1, []float64{1.5}})
	ref = genDense(134, 22*60)
	gs = translateCues(135, ref, cleanTrans)
	check(t, ref, gs, 24/ntsc, -0.5, want{24 / ntsc, []float64{-0.5}})
	// A short clip is too few cues for a reliable check: unchecked, not guessed.
	ref = genDense(132, 3*60)
	sub := release(translateCues(133, ref, cleanTrans), 25/ntsc, -0.5)
	if _, err := Align(ref, sub, Options{}); !errors.Is(err, ErrSubtitleTooSparse) {
		t.Errorf("3-min clip: %v", err)
	}
}

func TestSnapRatio(t *testing.T) {
	cases := []struct {
		fitted, tmax, want float64
	}{
		{25/ntsc + 1e-5, 7200, 25 / ntsc},    // film: snaps
		{1 - 2e-5, 7200, 1},                  // film: snaps to 1
		{24/ntsc - 2e-5, 22 * 60, 24 / ntsc}, // episode, 24/23.976
		{1.0009, 200, 24 / ntsc},             // short clip: the nearest, not the first within reach
		{1.0005, 200, 1.0005},                // halfway between 1 and 24/23.976: ambiguous, keep
		{1.0004, 7200, 1.0004},               // film: 2.9 s from 1 at the end, no snap
	}
	for _, c := range cases {
		if got := snapRatio(c.fitted, c.tmax); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("snapRatio(%.6f, %v) = %.6f, want %.6f", c.fitted, c.tmax, got, c.want)
		}
	}
}

// A translation retimed to other reading-speed rules: starts and ends move
// by up to ±0.3–0.8 s, many cues merged or split. The correction must still
// be found and accepted with margin.
func TestAlignRealisticRetime(t *testing.T) {
	d := DefaultOptions()
	for i, js := range []float64{0.3, 0.5, 0.8} {
		ref := genReference(140+uint64(i), film)
		gs := translateCues(150+uint64(i), ref, transOpts{merge: 0.3, split: 0.15, omit: 0.1, add: 0.08})
		sub := retime(release(gs, ntsc/25, 2), js, uint64(i))
		res, err := Align(ref, sub, Options{})
		if err != nil {
			t.Errorf("±%vs: %v (score %.3f worst %.3f)", js, err, res.Score, res.WorstWindow)
			continue
		}
		if math.Abs(res.Ratio-ntsc/25) > 1e-5 || len(res.Segments) != 1 || (res.Segments[0].Offset-sec(2)).Abs() > 250*time.Millisecond {
			t.Errorf("±%vs: ratio %.6f segments %+v", js, res.Ratio, res.Segments)
		}
		if js <= 0.5 && (res.Score < d.MinScore+0.15 || res.WorstWindow < d.MinWindowScore+0.15) {
			t.Errorf("±%vs: accepted without margin: score %.3f worst %.3f", js, res.Score, res.WorstWindow)
		}
		t.Logf("retimed ±%vs: score %.3f worst window %.3f", js, res.Score, res.WorstWindow)
	}
}

func TestAlignMalformedCue(t *testing.T) {
	ref := genReference(160, film)
	sub := release(translateCues(161, ref, cleanTrans), 1, 1.5)
	sub = append(sub, Cue{sec(100), 9999 * time.Hour, "kapot"}, Cue{200 * time.Hour, 201 * time.Hour, "ook kapot"})
	ref = append(slices.Clone(ref), Cue{sec(50), 9999 * time.Hour, "broken"})
	t0 := time.Now()
	res, err := Align(ref, sub, Options{})
	if took := time.Since(t0); took > time.Second {
		t.Errorf("took %v", took)
	}
	if err != nil || len(res.Segments) != 1 || (res.Segments[0].Offset-sec(1.5)).Abs() > tolerance {
		t.Errorf("err %v, segments %+v", err, res.Segments)
	}
	if res.Dropped != 2 {
		t.Errorf("dropped %d, want the 2 malformed cues", res.Dropped)
	}
}

func TestAlignExtraBeyondReference(t *testing.T) {
	ref := genReference(170, 42*60)
	gs := translateCues(172, ref, cleanTrans)
	end := gs[len(gs)-1].us
	gs = addToRelease(173, gs, end+40, 60, 20) // after the film's last line
	gs = addToRelease(171, gs, 0, 60, 20)      // a recap at the start
	check(t, ref, gs, 1, 0, want{1, []float64{-60}})
}

func TestIsIdentity(t *testing.T) {
	r := Result{Ratio: 1, Segments: []Segment{{0, 30 * time.Millisecond}}}
	if !r.IsIdentity(50*time.Millisecond) || r.IsIdentity(10*time.Millisecond) {
		t.Error("offset tolerance")
	}
	for _, other := range []Result{
		{Ratio: 25 / ntsc, Segments: r.Segments},
		{Ratio: 1, Segments: []Segment{{0, 0}, {time.Hour, 0}}},
		{Ratio: 1, Segments: r.Segments, Dropped: 1},
	} {
		if other.IsIdentity(time.Second) {
			t.Errorf("%+v is no identity", other)
		}
	}
}

func TestAlignDoesNotModifyInput(t *testing.T) {
	ref := genReference(25, 1800)
	sub := release(translateCues(26, ref, cleanTrans), 1, 2)
	before := append([]Cue(nil), sub...)
	if _, err := Align(ref, sub, Options{}); err != nil {
		t.Fatal(err)
	}
	for i := range sub {
		if sub[i] != before[i] {
			t.Fatalf("cue %d modified", i)
		}
	}
}

func BenchmarkAlign(b *testing.B) {
	ref := genReference(27, film)
	gs := translateCues(28, ref, cleanTrans)
	gs = cutFromRelease(gs, 4000, 30)
	sub := release(gs, 25/ntsc, 2.5)
	b.Logf("%d reference cues, %d subtitle cues", len(ref), len(sub))
	b.ResetTimer()
	for b.Loop() {
		if _, err := Align(ref, sub, Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSignals(t *testing.T) {
	s := extractSignals("<i>Waar is Anna?</i>\n- Ze is in Rotterdam, 1984.")
	if !s.italic || !s.question || s.lines != 2 || s.exclaim {
		t.Errorf("flags: %+v", s)
	}
	if len(s.digits) != 1 || s.digits[0] != "1984" {
		t.Errorf("digits: %v", s.digits)
	}
	if len(s.names) != 2 || s.names[0] != "anna" || s.names[1] != "rotterdam" {
		t.Errorf("names: %v (sentence starts must not count)", s.names)
	}
	en := extractSignals("Where's Anna? It was 1984!")
	if f := similarity(&s, &en); f >= 0.5*0.6 {
		t.Errorf("similarity = %.2f, want shared digits and name to count", f)
	}
	none := extractSignals("Okay.")
	if f := similarity(&s, &none); f != 1 {
		t.Errorf("unrelated similarity = %.2f", f)
	}
}
