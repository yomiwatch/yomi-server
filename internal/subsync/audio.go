package subsync

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

var (
	// ErrSpeechTooSparse: the audio has too little detected speech (under
	// 60 s) to align against. Treat the subtitle as unchecked.
	ErrSpeechTooSparse = errors.New("subsync: too little speech in the audio")
	// ErrAudioInconclusive: the subtitle could not be aligned to the speech
	// with confidence (one of the AudioOptions checks failed). AlignAudio
	// still returns its best attempt alongside.
	ErrAudioInconclusive = errors.New("subsync: subtitle does not clearly match the audio")
)

// AudioOptions tune AlignAudio. A zero field means "use the
// DefaultAudioOptions value".
type AudioOptions struct {
	MinScore       float64 // accept at or above this Score
	MinWindowScore float64 // and with WorstWindow at or above this
	MinPeak        float64 // and the centered correlation at the fit at least this many times the best one more than 3 s away
	MinAgreement   float64 // and at least this share of 120 s windows finding the same offset (within 0.5 s)
}

// DefaultAudioOptions are the acceptance thresholds of AlignAudio, tuned
// on real videos (tools/subsync-tune -audio): 43 videos (28 episodes, 15
// films; 38 with a 5.1 mix, 5 stereo; speech from internal/speech),
// ground truth Align(embedded English track, sidecar subtitle), 214 right
// pairs (each sidecar as is, +3.7 s, −8 s, ×25/23.976, ×23.976/25) and 1806
// cross pairs (every video's speech against every other video's sidecar):
//
//	            right min / median     cross max   cross max among those
//	                                               passing the other checks
//	Score       0.251 / 0.625          0.516       none pass (≤ 0.170 for agreement alone)
//	WorstWindow −0.900 / 0.037         0.213       — (not used, see below)
//	peak        1.025 / 2.460          +Inf        none pass (0 for agreement alone)
//	agreement   0.000 / 0.583          0.500       0.105
//
// No measure separates on its own; together they do: every cross pair is
// rejected, and agreement does most of it (MinAgreement 0.22 is 2.1× the
// best cross pair passing Score and peak). Right minima without the one
// video rejected (an animated episode with speech detected in 86% of its
// runtime: agreement 0, peak 1.04): Score 0.251, peak 1.284, agreement 0.24.
// WorstWindow does not separate (right pairs reach −0.90 in films with long
// music or action stretches) and is off. Offset error of the 209 accepted
// right pairs: median 0.11 s, max 0.75 s where speech is detected in most of
// the runtime (one film left out: its embedded track itself is 17.3 s off
// the audio, which AlignAudio finds).
func DefaultAudioOptions() AudioOptions {
	return AudioOptions{MinScore: 0.2, MinWindowScore: math.Inf(-1), MinPeak: 1.2, MinAgreement: 0.22}
}

func (o AudioOptions) withDefaults() AudioOptions {
	d := DefaultAudioOptions()
	if o.MinScore <= 0 {
		o.MinScore = d.MinScore
	}
	if o.MinWindowScore <= 0 {
		o.MinWindowScore = d.MinWindowScore
	}
	if o.MinPeak <= 0 {
		o.MinPeak = d.MinPeak
	}
	if o.MinAgreement <= 0 {
		o.MinAgreement = d.MinAgreement
	}
	return o
}

// Provisional, synthetic data; tuned in a later task.
const (
	minSpeech   = 60.0 // s of detected speech needed
	speechPad   = 0.2  // s added to both ends of each speech interval (detectors clip onsets and tails)
	cueMergeGap = 0.3  // s, cues closer than this are one stretch of speech
	onsetTol    = 1.0  // s, a cue start this close to a speech onset is used for the offset refinement
	peakAway    = 3.0  // s, the second-best correlation is taken at least this far from the best
	agreeTol    = 0.5  // s, a window whose own offset is this close to the fit agrees
)

// AlignAudio corrects sub against speech, the stretches of speech detected
// in the video's audio: one ratio (from the known frame-rate changes) and one
// offset within ±120 s. It is the fallback when there is no reference
// subtitle; speech carries no words, so only timing is compared, and jumps
// (cut or added scenes) are not looked for.
//
// Cues that are only a sound or music (“[door slams]”, “♪ … ♪”) are not used
// for the fit but are corrected along. Cues placed before 0 or more than 30 s
// after the last speech are dropped, as are malformed ones.
//
// Score and WorstWindow are chance-corrected shares of cue time overlapping
// speech (0 is what the subtitle scores at wrong offsets, 1 is all cue time
// on speech). It returns ErrSpeechTooSparse (under 60 s of speech) or
// ErrSubtitleTooSparse (under 150 cues of speech), and ErrAudioInconclusive
// with the best attempt when any AudioOptions check fails.
func AlignAudio(speech []Interval, subIn []Cue, o AudioOptions) (Result, error) {
	res, _, err := AlignAudioChecks(speech, subIn, o)
	return res, err
}

// AudioChecks are AlignAudio's acceptance measures besides Score and
// WorstWindow (see AudioOptions.MinPeak and MinAgreement).
type AudioChecks struct{ Peak, Agreement float64 }

// AlignAudioChecks is AlignAudio that also reports the peak sharpness and
// window agreement, to tune the AudioOptions.
func AlignAudioChecks(speech []Interval, subIn []Cue, o AudioOptions) (Result, AudioChecks, error) {
	o = o.withDefaults()
	var raw []iv
	for _, s := range speech {
		raw = append(raw, iv{secs(s.Start), secs(s.End)})
	}
	sort.Slice(raw, func(i, j int) bool { return raw[i].s < raw[j].s })
	raw = union(raw)
	if length(raw) < minSpeech {
		return Result{}, AudioChecks{}, ErrSpeechTooSparse
	}
	var order []int // usable subtitle cues, by start
	for i, c := range subIn {
		if sane(c) {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return subIn[order[a]].Start < subIn[order[b]].Start })
	ts := make([]iv, len(order))
	var spoken []iv // the cues used for the fit
	for k, i := range order {
		s := secs(subIn[i].Start)
		ts[k] = iv{s, math.Max(s, secs(subIn[i].End))}
		if !soundOnly(subIn[i].Text) {
			spoken = append(spoken, ts[k])
		}
	}
	if len(spoken) < minSubCues {
		return Result{}, AudioChecks{}, ErrSubtitleTooSparse
	}
	rx := newSpeechIndex(raw)

	// Global fit: best ratio and offset by overlap with the speech.
	r0, b0, bestQ := 1.0, 0.0, -1.0
	for _, r := range ratios {
		u := mergeClose(scale(spoken, r))
		off, ov := rx.bestOffset(u, -maxOffset, maxOffset)
		if q := ov / length(u); q > bestQ+1e-6 {
			r0, b0, bestQ = r, off, q
		}
	}
	xs := mergeClose(scale(spoken, r0))
	// The overlap optimum is pulled by cue ends lingering after the speech;
	// cue starts sit on speech onsets.
	b := onsetOffset(raw, xs, b0)

	res := Result{Ratio: r0, Segments: []Segment{{Offset: dur(b)}}, Dropped: len(subIn) - len(order)}
	lastSpeech := raw[len(raw)-1].e
	for k, i := range order {
		s, e := r0*ts[k].s+b, r0*ts[k].e+b
		if e <= 0 || s > lastSpeech+endMargin {
			res.Dropped++
			continue
		}
		res.Cues = append(res.Cues, Cue{Start: max(dur(s), 0), End: dur(e), Text: subIn[i].Text})
	}

	res.Score = rx.audioScore(xs, b)
	wins := audioWindows(xs)
	res.WorstWindow = res.Score // min(Score, every window's score)
	agree := 0
	for _, w := range wins {
		res.WorstWindow = math.Min(res.WorstWindow, rx.audioScore(w, b))
		if math.Abs(rx.localOffset(raw, w, b)-b) <= agreeTol {
			agree++
		}
	}
	agreement := 1.0
	if len(wins) > 0 {
		agreement = float64(agree) / float64(len(wins))
	}
	ch := AudioChecks{Peak: rx.peak(xs, b), Agreement: agreement}

	if res.Score < o.MinScore || res.WorstWindow < o.MinWindowScore || ch.Peak < o.MinPeak || ch.Agreement < o.MinAgreement {
		return res, ch, ErrAudioInconclusive
	}
	return res, ch, nil
}

var bracketRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)

// soundOnly reports whether a cue is no speech: only bracketed sound
// descriptions, a music mark, or nothing.
func soundOnly(text string) bool {
	if strings.ContainsAny(text, "♪♫") {
		return true
	}
	rest := bracketRe.ReplaceAllString(tagRe.ReplaceAllString(text, ""), "")
	return !strings.ContainsFunc(rest, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// newSpeechIndex indexes speech intervals (seconds, sorted and disjoint)
// like a reference subtitle without text, padded by speechPad.
func newSpeechIndex(raw []iv) *refIndex {
	padded := make([]iv, len(raw))
	for i, c := range raw {
		padded[i] = iv{c.s - speechPad, c.e + speechPad}
	}
	rx := &refIndex{union: union(padded)}
	for _, c := range rx.union {
		rx.cues = append(rx.cues, c)
		rx.ends = append(rx.ends, c.e)
	}
	rx.sig = make([]signals, len(rx.cues))
	rx.first, rx.raster = raster(rx.union)
	return rx
}

// mergeClose merges intervals (sorted by start) less than cueMergeGap apart.
func mergeClose(in []iv) []iv {
	var out []iv
	for _, c := range in {
		if n := len(out); n > 0 && c.s-out[n-1].e < cueMergeGap {
			out[n-1].e = math.Max(out[n-1].e, c.e)
			continue
		}
		out = append(out, c)
	}
	return out
}

// onsetOffset refines offset b: the median distance from each placed cue
// start to the nearest speech onset, over those within onsetTol.
func onsetOffset(raw, xs []iv, b float64) float64 {
	var ds []float64
	for _, c := range xs {
		t := c.s + b
		i := sort.Search(len(raw), func(i int) bool { return raw[i].s >= t })
		best := math.Inf(1)
		for _, j := range [2]int{i - 1, i} {
			if j >= 0 && j < len(raw) && math.Abs(raw[j].s-t) < math.Abs(best) {
				best = raw[j].s - t
			}
		}
		if math.Abs(best) < onsetTol {
			ds = append(ds, best)
		}
	}
	if len(ds) == 0 {
		return b
	}
	slices.Sort(ds)
	m := ds[len(ds)/2]
	if len(ds)%2 == 0 {
		m = (ds[len(ds)/2-1] + m) / 2
	}
	return b + m
}

// audioScore is the chance-corrected share of u's time on speech at offset
// b: (S − N)/(1 − N), with N the mean share at the nullShifts.
func (rx *refIndex) audioScore(u []iv, b float64) float64 {
	l := length(u)
	if l == 0 {
		return 0
	}
	S, N := rx.overlapAt(u, b)/l, 0.0
	for _, d := range nullShifts {
		N += rx.overlapAt(u, b+d) / l
	}
	N /= float64(len(nullShifts))
	if N >= 1 {
		return 0
	}
	return (S - N) / (1 - N)
}

// audioWindows cuts xs into windows of windowLen every windowStep seconds,
// keeping those with at least minWindowCues intervals.
func audioWindows(xs []iv) [][]iv {
	var out [][]iv
	i0 := 0
	for t := xs[0].s; t <= xs[len(xs)-1].s; t += windowStep {
		for i0 < len(xs) && xs[i0].s < t {
			i0++
		}
		i1 := i0
		for i1 < len(xs) && xs[i1].s < t+windowLen {
			i1++
		}
		if i1-i0 >= minWindowCues {
			out = append(out, xs[i0:i1])
		}
	}
	return out
}

// centered is the raster correlation of u with the speech for every offset
// k·binSize in [lo, hi] (from k0 on), less what u's span would collect if
// its cue time were spread evenly over it. A stretch of continuous speech
// or music then gains nothing: only cues on speech and gaps on silence
// count.
func (rx *refIndex) centered(u []iv, lo, hi float64) (k0 int, vals []float64) {
	span := []iv{{u[0].s, u[len(u)-1].e}}
	rho := float32(length(u) / length(span))
	k0, cs := rx.correlate(u, lo, hi)
	_, ss := rx.correlate(span, lo, hi)
	vals = make([]float64, len(cs))
	for i := range cs {
		vals[i] = float64(cs[i] - rho*ss[i])
	}
	return k0, vals
}

// peak is the sharpness of the fit at offset b: the best centered
// correlation of u over ±maxOffset divided by the best one more than
// peakAway from it. It is 0 when the best is not positive or does not lie
// within agreeTol of b, plus one raster bin: the raster cannot place it finer,
// and cue ends lingering after the speech pull it about 0.3 s early.
func (rx *refIndex) peak(u []iv, b float64) float64 {
	k0, vals := rx.centered(u, -maxOffset, maxOffset)
	bi := 0
	for i, v := range vals {
		if v > vals[bi] {
			bi = i
		}
	}
	if vals[bi] <= 0 || math.Abs(float64(k0+bi)*binSize-b) > agreeTol+binSize {
		return 0
	}
	away := int(peakAway / binSize)
	second := 0.0
	for i, v := range vals {
		if (i-bi > away || bi-i > away) && v > second {
			second = v
		}
	}
	if second <= 0 {
		return math.Inf(1)
	}
	return vals[bi] / second
}

// localOffset is the best offset of window w within b±maxOffset: by
// centered correlation, then refined on the speech onsets.
func (rx *refIndex) localOffset(raw, w []iv, b float64) float64 {
	k0, vals := rx.centered(w, b-maxOffset, b+maxOffset)
	bi := 0
	for i, v := range vals {
		if v > vals[bi] {
			bi = i
		}
	}
	return onsetOffset(raw, w, float64(k0+bi)*binSize)
}
