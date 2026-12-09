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
// DefaultAudioOptions value" (MinWindowScore: only exactly 0, so a negative
// threshold can be asked for).
type AudioOptions struct {
	MinScore       float64 // accept at or above this Score
	MinWindowScore float64 // and with WorstWindow at or above this
	MinPeak        float64 // and the centered correlation at the fit at least this many times the best one more than 3 s away
	MinAgreement   float64 // and at least this share of 120 s windows finding the same offset (within 0.5 s)
	MaxPartial     float64 // and no head or tail of the subtitle gaining more than this (Score × its share) at another offset ≥ 1 s away
	MaxSpread      float64 // and the agreeing windows' offsets with an interquartile range of at most this (s)
}

// DefaultAudioOptions are the acceptance thresholds of AlignAudio, tuned
// on real videos (tools/subsync-tune -audio): 43 videos (28 episodes, 15
// films; 38 with a 5.1 mix, 5 stereo; speech from internal/speech), ground
// truth Align(embedded text track, sidecar subtitle). 257 right pairs (each
// embedded track as is; each sidecar as is, +3.7 s, −8 s, ×25/23.976,
// ×23.976/25), 1806 cross pairs (every video's speech against every other
// video's sidecar) and 258 partial pairs (each embedded track shifted ±6 s
// from 30, 50 and 70% of its cues on):
//
//	              accepted right        best cross / partial pair passing
//	              min / median / max    the other four checks
//	Score         0.276 / 0.657 / —     none / none
//	peak          1.284 / 2.510 / —     none / none
//	agreement     0.240 / 0.589 / —     0.105 (2.1× below 0.22) / none
//	Partial       — / 0.000 / 0.022     none / 0.033 (1.2× above 0.027)
//	Spread        — / 0.035 / 0.370     none / none
//	WorstWindow   −1.044 / 0.118 / —    not used: right pairs go far below
//	                                    the cross pairs' 0.213
//
// Agreement is the measure that separates the cross pairs and Partial the
// one that separates the partial pairs: no cross or partial pair fails only
// Score, peak or Spread. Accepted: 0 of 1806 cross, 0 of 258 partial pairs.
// Rejected: 5 right pairs, all of one video (an animated episode with speech
// detected in 86% of its runtime: agreement 0, peak 1.04).
//
// A wrong part under ~15% of the cue time can pass (parts that small are
// not tested, to keep chance matches of short stretches such as songs out):
// with ±6 s on the first or last 10%, 128 of 172 were accepted, on 20%
// 6 of 172. The fit then follows the rest, so the result is no worse than
// the subtitle was.
//
// Spread does not predict the error on this data. MaxSpread 0.4 rejects
// windows that only agree within agreeTol (uniform in ±0.5 s gives 0.5).
// Offset error of the 252 accepted right pairs: median 52 ms, max 0.32 s.
// This leaves out three videos whose embedded track is itself off the audio
// by 17.4, 1.16 and 0.52 s, as AlignAudio of the track finds. Against that
// corrected truth their errors are 0.00, 0.29 and 0.07 s. The first two
// are confirmed by every offset estimator and a raw overlap scan. The
// 0.52 s rests on AlignAudio's own −0.52 s alone and is unproven.
func DefaultAudioOptions() AudioOptions {
	return AudioOptions{MinScore: 0.2, MinWindowScore: math.Inf(-1), MinPeak: 1.2, MinAgreement: 0.22, MaxPartial: 0.027, MaxSpread: 0.4}
}

func (o AudioOptions) withDefaults() AudioOptions {
	d := DefaultAudioOptions()
	if o.MinScore <= 0 {
		o.MinScore = d.MinScore
	}
	if o.MinWindowScore == 0 {
		o.MinWindowScore = d.MinWindowScore
	}
	if o.MinPeak <= 0 {
		o.MinPeak = d.MinPeak
	}
	if o.MinAgreement <= 0 {
		o.MinAgreement = d.MinAgreement
	}
	if o.MaxPartial <= 0 {
		o.MaxPartial = d.MaxPartial
	}
	if o.MaxSpread <= 0 {
		o.MaxSpread = d.MaxSpread
	}
	return o
}

// Used in the tuning on 43 real videos (see DefaultAudioOptions).
const (
	minSpeech   = 60.0 // s of detected speech needed
	speechPad   = 0.2  // s added to both ends of each speech interval (detectors clip onsets and tails)
	cueMergeGap = 0.3  // s, cues closer than this are one stretch of speech
	onsetTol    = 1.0  // s, a cue start this close to a speech onset is used for the offset refinement
	peakAway    = 3.0  // s, the second-best correlation is taken at least this far from the best
	agreeTol    = 0.5  // s, a window whose own offset is this close to the fit agrees
)

// Tuned with the AudioOptions (see DefaultAudioOptions).
const (
	partialAway    = 1.0  // s, another offset for part of the subtitle is at least this far from the fit
	partialRange   = 30.0 // s, and at most this far
	minPartShare   = 0.15 // a part has at least this share of the cue time
	identityMargin = 0.02 // ratio 1, offset 0 is kept when its Score is within this of the fit's
	identityMax    = 0.3  // s, and the fit's offset within this of 0
)

// AlignAudio corrects sub against speech, the stretches of speech detected
// in the video's audio: one ratio (from the known frame-rate changes) and one
// offset within ±120 s. It is the fallback when there is no reference
// subtitle; speech carries no words, so only timing is compared. Jumps (cut
// or added scenes) are not corrected: a subtitle of which a head or tail
// fits better at another offset is inconclusive (MaxPartial). A fit within
// 0.3 s of the subtitle as it is, and scoring hardly better, returns ratio 1
// and offset 0: the subtitle is left as it is.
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
// WorstWindow (see AudioOptions).
type AudioChecks struct{ Peak, Agreement, Partial, Spread float64 }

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
	b := onsetOffset(raw, xs, b0)
	// A subtitle that is nearly right stays as it is: the fit is only as
	// precise as the detected speech edges.
	if r0 == 1 && math.Abs(b) <= identityMax && rx.audioScore(xs, 0) >= rx.audioScore(xs, b)-identityMargin {
		b = 0
	}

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
	var agreeing []float64      // the offsets of the windows agreeing with the fit
	for _, w := range wins {
		res.WorstWindow = math.Min(res.WorstWindow, rx.audioScore(w, b))
		if lo := rx.localOffset(raw, w, b); math.Abs(lo-b) <= agreeTol {
			agreeing = append(agreeing, lo)
		}
	}
	ch := AudioChecks{Peak: rx.peak(xs, b), Agreement: 1}
	if len(wins) > 0 {
		ch.Agreement = float64(len(agreeing)) / float64(len(wins))
	}
	ch.Partial = rx.partialGain(raw, xs, b)
	ch.Spread = iqr(agreeing)

	if res.Score < o.MinScore || res.WorstWindow < o.MinWindowScore || ch.Peak < o.MinPeak || ch.Agreement < o.MinAgreement ||
		ch.Partial > o.MaxPartial || ch.Spread > o.MaxSpread {
		return res, ch, ErrAudioInconclusive
	}
	return res, ch, nil
}

var bracketRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)

// soundOnly reports whether a cue is no speech: only bracketed sound
// descriptions, music (a ♪ anywhere, or a line starting with "* " or "# "
// or ending in "*" or " #": lyrics marked without ♪), or nothing. Sung
// lyrics repeat with the song, so they also match a shifted copy of it.
func soundOnly(text string) bool {
	if strings.ContainsAny(text, "♪♫") {
		return true
	}
	plain := tagRe.ReplaceAllString(text, "")
	for _, l := range strings.Split(plain, "\n") {
		l = strings.TrimSpace(l)
		if l == "*" || l == "#" || strings.HasPrefix(l, "* ") || strings.HasPrefix(l, "# ") ||
			strings.HasSuffix(l, "*") || strings.HasSuffix(l, " #") {
			return true
		}
	}
	rest := bracketRe.ReplaceAllString(plain, "")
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

// onsetOffset refines offset b (on the raster of the coarse search) halfway
// towards the speech onsets: by half the median distance from each placed
// cue start to the nearest speech onset, over those within onsetTol. The
// overlap optimum is pulled early by cues lingering after the speech, the
// onsets late where the detector starts speech late; halfway between them
// is the most precise on 43 real videos (median 0.07 s, max 0.32 s against
// the ground truth, where the overlap alone reaches 0.65 s, the onsets alone
// 0.42 s, and cue ends vary with the subtitle's own timing style).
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
	return b + medianOf(ds)/2
}

// medianOf is the median of xs (sorted in place), 0 if empty.
func medianOf(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	slices.Sort(xs)
	m := xs[len(xs)/2]
	if len(xs)%2 == 0 {
		m = (xs[len(xs)/2-1] + m) / 2
	}
	return m
}

// iqr is the interquartile range of xs (sorted in place), 0 with fewer than 4.
func iqr(xs []float64) float64 {
	if len(xs) < 4 {
		return 0
	}
	slices.Sort(xs)
	q := func(p float64) float64 {
		f := p * float64(len(xs)-1)
		i := int(f)
		if i+1 >= len(xs) {
			return xs[i]
		}
		return xs[i] + (f-float64(i))*(xs[i+1]-xs[i])
	}
	return q(0.75) - q(0.25)
}

// partialGain tests whether part of the subtitle belongs at another
// offset: for the head and the tail of xs split at every 5% of its
// intervals, each with at least minPartShare of the cue time, the best
// offset partialAway to partialRange from the fit b (by
// centered correlation, refined on the speech onsets), and how much more of
// the part's time is on speech there than at b, chance-corrected and
// weighted by the part's share. It returns the largest such gain.
func (rx *refIndex) partialGain(raw, xs []iv, b float64) float64 {
	total, best := length(xs), 0.0
	for step := 1; step < 20; step++ {
		k := step * len(xs) / 20
		for _, part := range [2][]iv{xs[:k], xs[k:]} {
			if len(part) < minWindowCues || length(part) < minPartShare*total {
				continue
			}
			k0, vals := rx.centered(part, b-partialRange, b+partialRange)
			bi := -1
			for i, v := range vals {
				if math.Abs(float64(k0+i)*binSize-b) >= partialAway && (bi < 0 || v > vals[bi]) {
					bi = i
				}
			}
			if bi < 0 {
				continue
			}
			o := onsetOffset(raw, part, float64(k0+bi)*binSize)
			gain := (rx.audioScore(part, o) - rx.audioScore(part, b)) * length(part) / total
			best = max(best, gain)
		}
	}
	return best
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
