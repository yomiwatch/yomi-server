package subsync

import (
	"errors"
	"math"
	"slices"
	"sort"
	"time"
)

var (
	// ErrNoMatch: the subtitle could not be aligned well enough (Score below
	// MinScore, or a part of the film below MinWindowScore). Align still
	// returns its best attempt alongside.
	ErrNoMatch = errors.New("subsync: subtitle does not match the reference")
	// ErrReferenceTooSparse: the reference has too few cues (fewer than 30, or
	// fewer than 0.3× the subtitle's, like a forced track) to check against.
	// Treat the subtitle as unchecked rather than wrong.
	ErrReferenceTooSparse = errors.New("subsync: reference has too few cues")
	// ErrSubtitleTooSparse: the subtitle has too few cues (fewer than 150,
	// as in short clips and forced tracks, or fewer than 0.3× the
	// reference's) for a reliable check: a match by chance would be likely.
	// Treat it as unchecked.
	ErrSubtitleTooSparse = errors.New("subsync: subtitle has too few cues")
)

// Segment: from subtitle time From (after the ratio is applied) on, Offset is
// added. The first segment has From 0 and also covers negative times.
type Segment struct {
	From   time.Duration
	Offset time.Duration
}

// Result is a correction: a cue at subtitle time t belongs at
// Ratio·t + Offset of the last segment whose From ≤ Ratio·t. Cues holds the
// corrected cues (sorted, without the Dropped ones: lines of a scene this
// video does not have, lines placed before 0 or well past the reference's
// last cue, and malformed cues).
//
// Score is chance-corrected: 0 is what the same subtitle scores when placed
// at an arbitrary wrong offset (±20–120 s) against this reference, 1 is every
// cue landing on a reference cue with both its start and end. WorstWindow is
// the same measure over the worst stretch of about a tenth of the cues, so a
// subtitle that is right for half the film only is caught.
type Result struct {
	Ratio       float64
	Segments    []Segment
	Score       float64
	WorstWindow float64
	Dropped     int
	Cues        []Cue
}

// IsIdentity reports whether the correction changes nothing that matters:
// ratio 1, one segment with |offset| ≤ tol and no cue dropped. The original
// file can then be served as is.
func (r Result) IsIdentity(tol time.Duration) bool {
	return r.Ratio == 1 && len(r.Segments) == 1 && r.Segments[0].Offset.Abs() <= tol && r.Dropped == 0
}

// Options tune Align. A zero field means "use the DefaultOptions value", so
// a threshold of exactly 0 cannot be asked for (use a tiny positive value).
type Options struct {
	MinScore       float64 // accept at or above this Score
	MinWindowScore float64 // and with WorstWindow at or above this
	MaxSegments    int     // at most this many segments (jumps + 1)
	SplitPenalty   float64 // cost of a jump, in "badly placed cues"
}

// DefaultOptions are the thresholds tuned on real subtitle pairs with
// tools/subsync-tune (see below).
func DefaultOptions() Options {
	// Tuned on real English/Dutch pairs (25 episodes and films; embedded
	// tracks of one release, plus shifted and 25↔23.976 variants, and 600
	// cross pairs): wrong pairs scored at most 0.115 with a worst window of
	// at most −0.014; right pairs at least 0.535 and 0.172. MinScore stays
	// at 0.25 (over twice the best wrong pair) so very loosely timed right
	// subtitles (±0.8 s, ~0.28) still pass; MinWindowScore sits in the
	// middle of its gap. MaxSegments went from 4 to 8 (beyond 4 only with
	// jumps of at most 10 s) after a check on 102 pairs of one library
	// (76 right, 26 out of sync under 4, many of those a staircase of
	// 2 s jumps at the ad breaks): all right pairs still pass, 17 of the 26
	// now pass, and none of the 10302 cross pairs.
	return Options{MinScore: 0.25, MinWindowScore: 0.07, MaxSegments: 8, SplitPenalty: 6}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions()
	if o.MinScore <= 0 {
		o.MinScore = d.MinScore
	}
	if o.MinWindowScore <= 0 {
		o.MinWindowScore = d.MinWindowScore
	}
	if o.MaxSegments <= 0 {
		o.MaxSegments = d.MaxSegments
	}
	if o.SplitPenalty <= 0 {
		o.SplitPenalty = d.SplitPenalty
	}
	return o
}

const ntsc = 24000.0 / 1001

// Ratios tried for the global fit: none, and the usual frame-rate changes
// (PAL speed-up 25 ↔ 23.976, 24 ↔ 23.976, 25 ↔ 24).
var ratios = []float64{1, 25 / ntsc, ntsc / 25, 24 / ntsc, ntsc / 24, 25.0 / 24, 24.0 / 25}

const (
	minCues         = 30          // reference cues needed; also the smallest score window
	minSubCues      = 150         // subtitle cues needed: below, a chance match is too likely (short clips)
	minCueShare     = 0.3         // each side needs this share of the other's cues
	maxCueLen       = 60.0        // s, longer cues are malformed and ignored
	maxTime         = 12 * 3600.0 // s, cues starting later are malformed
	minSignificance = 4.0         // Score·√cues must reach this: few cues need a higher score
	endMargin       = 30.0        // s, cues placed later than this after the reference's last cue are dropped
	binSize         = 0.5         // s, raster of the coarse offset search
	maxOffset       = 120.0       // s, global offset search range (± around 0)
	windowLen       = 120.0       // s, local offset windows
	windowStep      = 60.0
	minWindowCues   = 6
	minQuality      = 0.45 // share of a window's speech overlapping the reference
	clusterTol      = 0.3  // s, local offsets this close are one candidate
	maxCands        = 16
	maxSlope        = 0.003 // residual drift after the ratio, relative
	dropCost        = 0.55  // per cue in a dropped (cut) scene
	dropPenalty     = 1.0   // for starting a dropped scene
	minAnchors      = 8     // well-placed cues a segment needs to exist
	anchorTol       = 0.5   // s, a boundary this close is an anchor
	snapTol         = 0.25  // s, snap the ratio to a known one if it moves the end less
	mergeTol        = 0.15  // s, neighbouring segments this close in offset are merged
	fewSegments     = 4     // the small segment budget align also tries
	maxSmallJump    = 10.0  // s, jumps beyond the small budget must be this small (ad breaks: 1–3 s)
)

// iv is an interval in seconds.
type iv struct{ s, e float64 }

func secs(d time.Duration) float64 { return d.Seconds() }
func dur(s float64) time.Duration  { return time.Duration(math.Round(s * 1e9)) }

// union merges intervals (sorted by start) into disjoint ones.
func union(in []iv) []iv {
	var out []iv
	for _, c := range in {
		if c.e <= c.s {
			continue
		}
		if n := len(out); n > 0 && c.s <= out[n-1].e {
			out[n-1].e = math.Max(out[n-1].e, c.e)
			continue
		}
		out = append(out, c)
	}
	return out
}

func length(u []iv) float64 {
	t := 0.0
	for _, c := range u {
		t += c.e - c.s
	}
	return t
}

// raster returns the coverage per bin of size binSize, from bin first on.
func raster(u []iv) (first int, vals []float32) {
	if len(u) == 0 {
		return 0, nil
	}
	first = int(math.Floor(u[0].s / binSize))
	last := int(math.Floor(u[len(u)-1].e / binSize))
	vals = make([]float32, last-first+1)
	for _, c := range u {
		for b := int(math.Floor(c.s / binSize)); b <= int(math.Floor(c.e/binSize)); b++ {
			lo, hi := math.Max(c.s, float64(b)*binSize), math.Min(c.e, float64(b+1)*binSize)
			if hi > lo {
				vals[b-first] += float32((hi - lo) / binSize)
			}
		}
	}
	return first, vals
}

// refIndex holds the reference in the shapes the search needs.
type refIndex struct {
	cues   []iv // sorted by start
	sig    []signals
	ends   []float64 // sorted
	union  []iv
	first  int
	raster []float32
}

func newRefIndex(ref []Cue) *refIndex {
	rx := &refIndex{}
	sorted := slices.Clone(ref)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	for _, c := range sorted {
		if !sane(c) {
			continue
		}
		s, e := secs(c.Start), secs(c.End)
		e = math.Max(e, s)
		rx.cues = append(rx.cues, iv{s, e})
		rx.sig = append(rx.sig, extractSignals(c.Text))
		rx.ends = append(rx.ends, e)
	}
	sort.Float64s(rx.ends)
	rx.union = union(rx.cues)
	rx.first, rx.raster = raster(rx.union)
	return rx
}

// nearestStart returns the reference cue whose start is nearest t, and the distance.
func (rx *refIndex) nearestStart(t float64) (int, float64) {
	i := sort.Search(len(rx.cues), func(i int) bool { return rx.cues[i].s >= t })
	best, bd := -1, math.Inf(1)
	for _, j := range [2]int{i - 1, i} {
		if j >= 0 && j < len(rx.cues) {
			if d := math.Abs(rx.cues[j].s - t); d < bd {
				best, bd = j, d
			}
		}
	}
	return best, bd
}

// nearestEnd returns the signed distance from t to the nearest reference end.
func (rx *refIndex) nearestEnd(t float64) float64 {
	i := sort.SearchFloat64s(rx.ends, t)
	best := math.Inf(1)
	for _, j := range [2]int{i - 1, i} {
		if j >= 0 && j < len(rx.ends) && math.Abs(rx.ends[j]-t) < math.Abs(best) {
			best = rx.ends[j] - t
		}
	}
	return best
}

func (rx *refIndex) overlaps(s, e float64) bool {
	i := sort.Search(len(rx.union), func(i int) bool { return rx.union[i].e > s })
	return i < len(rx.union) && rx.union[i].s < e
}

// overlapAt is the exact overlap in seconds of u shifted by o with the reference.
func (rx *refIndex) overlapAt(u []iv, o float64) float64 {
	if len(u) == 0 {
		return 0
	}
	ref := rx.union
	j := sort.Search(len(ref), func(j int) bool { return ref[j].e > u[0].s+o })
	total := 0.0
	for _, c := range u {
		s, e := c.s+o, c.e+o
		for j < len(ref) && ref[j].e <= s {
			j++
		}
		for k := j; k < len(ref) && ref[k].s < e; k++ {
			total += math.Min(e, ref[k].e) - math.Max(s, ref[k].s)
		}
	}
	return total
}

// bestOffset finds the offset in [lo, hi] that maximises the overlap of u
// with the reference: a coarse search on the rasters, then two finer passes
// on exact overlaps. It returns the offset and the overlap.
func (rx *refIndex) bestOffset(u []iv, lo, hi float64) (float64, float64) {
	k0, sums := rx.correlate(u, lo, hi)
	bestK, best := 0, float32(-1)
	for i, sum := range sums {
		if sum > best {
			best, bestK = sum, k0+i
		}
	}
	o := float64(bestK) * binSize
	o = rx.refine(u, o, 0.75, 0.05)
	o = rx.refine(u, o, 0.05, 0.01)
	return o, rx.overlapAt(u, o)
}

// correlate returns the raster correlation of u with the reference for
// every offset k·binSize in [lo, hi], starting at k0.
func (rx *refIndex) correlate(u []iv, lo, hi float64) (k0 int, sums []float32) {
	first, vals := raster(u)
	type bin struct {
		i int
		v float32
	}
	var bins []bin
	for i, v := range vals {
		if v > 0 {
			bins = append(bins, bin{first + i - rx.first, v})
		}
	}
	k0 = int(math.Ceil(lo / binSize))
	for k := k0; k <= int(math.Floor(hi/binSize)); k++ {
		var sum float32
		for _, b := range bins {
			if j := b.i + k; j >= 0 && j < len(rx.raster) {
				sum += b.v * rx.raster[j]
			}
		}
		sums = append(sums, sum)
	}
	return k0, sums
}

// refine scans center±span in steps; on a plateau it takes the middle.
func (rx *refIndex) refine(u []iv, center, span, step float64) float64 {
	n := int(math.Round(span / step))
	best, lo, hi := -1.0, 0, 0
	for i := -n; i <= n; i++ {
		v := rx.overlapAt(u, center+float64(i)*step)
		switch {
		case v > best+1e-9:
			best, lo, hi = v, i, i
		case v > best-1e-9 && hi == i-1:
			hi = i
		}
	}
	return center + float64(lo+hi)/2*step
}

// window is a local offset measurement.
type window struct{ x, off, q float64 }

// Align corrects sub against ref, the reference subtitle of the same video
// (media time, correct by definition, usually another language). It returns
// ErrReferenceTooSparse or ErrSubtitleTooSparse when a side has too few
// cues to tell a match from chance, and ErrNoMatch (with the best attempt)
// when Score is below MinScore, WorstWindow below MinWindowScore, or Score
// not significant for the number of cues (Score·√cues < 4). Offsets and
// jumps beyond ±120 s are not synced: such a subtitle is rejected.
func Align(ref, sub []Cue, o Options) (Result, error) {
	res, _, err := align(ref, sub, o)
	return res, err
}

// align also reports per input cue whether it was kept.
func align(ref, subIn []Cue, o Options) (Result, []bool, error) {
	o = o.withDefaults()
	rx := newRefIndex(ref)
	var order []int // usable subtitle cues, by start
	for i, c := range subIn {
		if sane(c) {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return subIn[order[a]].Start < subIn[order[b]].Start })
	n := len(order)
	switch {
	case len(rx.cues) < minCues || float64(len(rx.cues)) < minCueShare*float64(n):
		return Result{}, nil, ErrReferenceTooSparse
	case n < minSubCues || float64(n) < minCueShare*float64(len(rx.cues)):
		return Result{}, nil, ErrSubtitleTooSparse
	}
	ts := make([]iv, n) // subtitle times, seconds
	sig := make([]signals, n)
	for k, i := range order {
		s := secs(subIn[i].Start)
		ts[k] = iv{s, math.Max(s, secs(subIn[i].End))}
		sig[k] = extractSignals(subIn[i].Text)
	}

	// 1. Global fit: best ratio and offset by overlap.
	r0, b0, bestQ := 1.0, 0.0, -1.0
	b1 := 0.0 // the best offset at ratio 1
	for _, r := range ratios {
		u := union(scale(ts, r))
		off, ov := rx.bestOffset(u, -maxOffset, maxOffset)
		if r == 1 {
			b1 = off
		}
		if q := ov / length(u); q > bestQ+1e-6 {
			r0, b0, bestQ = r, off, q
		}
	}
	xs := scale(ts, r0)

	// 2. Local offsets per window, a robust line through them, and the
	// offsets that stand out from the line as jump candidates.
	wins := localOffsets(rx, xs, b0)
	a, b := 0.0, b0
	{
		var px, py, pw []float64
		for _, w := range wins {
			if w.q >= minQuality {
				px, py, pw = append(px, w.x), append(py, w.x+w.off), append(pw, w.q)
			}
		}
		g := make([]int, len(px))
		sa, sb, _ := fitSegments(px, py, pw, g, 0, []float64{b0}, 1.0)
		if math.Abs(sa) <= maxSlope {
			a, b = sa, sb[0]
		}
	}
	cands := candidates(wins, a, b)

	// Hypotheses; the best placement of all is kept:
	//   - the line above;
	//   - flat: ratio 1, no slope, the jumps as candidates, small jumps only.
	//     A staircase of small jumps (a short gap at each ad break) looks like
	//     drift to the line and the global ratio.
	// Each with the full segment budget and with a small one: more segments
	// can buy a higher Score by dropping a stretch for which no segment is
	// left, which a few segments place well. Only small jumps may use more
	// than the small budget: with large ones, that many segments fit a wrong
	// subtitle nearly well enough to pass. An accepted placement beats one
	// that is not; then the higher Score wins.
	type hyp struct {
		xs       []iv
		r0, a, b float64
		cands    []float64
		small    bool // only small jumps
	}
	hyps := []hyp{{xs, r0, a, b, cands, false}}
	if r0 != 1 || a != 0 {
		w1 := localOffsets(rx, ts, b1)
		hyps = append(hyps, hyp{ts, 1, 0, b1, candidates(w1, 0, b1), true})
	}
	budgets := []int{o.MaxSegments}
	if o.MaxSegments > fewSegments {
		budgets = append(budgets, fewSegments)
	}
	accepted := func(r Result) bool {
		return r.Score >= o.MinScore && r.WorstWindow >= o.MinWindowScore && r.Score*math.Sqrt(float64(n)) >= minSignificance
	}
	var res Result
	var keep []bool
	for _, h := range hyps {
		for _, m := range budgets {
			ho := o
			ho.MaxSegments = m
			r, k := place(rx, ts, h.xs, sig, subIn, order, h.r0, h.a, h.b, h.cands, ho)
			if (h.small || len(r.Segments) > fewSegments) && !smallJumps(r.Segments) {
				continue
			}
			if keep == nil || accepted(r) && !accepted(res) || accepted(r) == accepted(res) && r.Score > res.Score {
				res, keep = r, k
			}
		}
	}

	keepIn := make([]bool, len(subIn))
	for k, i := range order {
		keepIn[i] = keep[k]
	}
	if !accepted(res) {
		return res, keepIn, ErrNoMatch
	}
	return res, keepIn, nil
}

// smallJumps reports whether no jump between segments exceeds
// maxSmallJump.
func smallJumps(segs []Segment) bool {
	for i := 1; i < len(segs); i++ {
		if (segs[i].Offset - segs[i-1].Offset).Abs() > dur(maxSmallJump) {
			return false
		}
	}
	return true
}

// place runs steps 3–5 of align for one hypothesis: ratio r0, the line
// a·x+b and the jump candidates cands relative to it.
func place(rx *refIndex, ts, xs []iv, sig []signals, subIn []Cue, order []int, r0, a, b float64, cands []float64, o Options) (Result, []bool) {
	n := len(ts)
	// 3. Segments: a Viterbi pass over the cues, each cue placed with one
	// candidate offset or dropped; a change of offset costs SplitPenalty.
	nc := len(cands)
	cost := make([]float64, n*nc)
	for i, c := range xs {
		for k, d := range cands {
			s := c.s + a*c.s + b + d
			e := c.e + a*c.e + b + d
			cost[i*nc+k] = rx.cueCost(s, e, &sig[i])
		}
	}
	enabled := make([]bool, nc)
	for k := range enabled {
		enabled[k] = true
	}
	var path []int // candidate per cue, -1 = dropped
	for {
		path = viterbi(cost, n, nc, enabled, o.MaxSegments, o.SplitPenalty)
		weak := weakestSegment(path, cost, nc)
		if weak < 0 {
			break
		}
		enabled[weak] = false
	}

	// 4. Refine: shared slope and one offset per segment, fit robustly on
	// the anchors (cue starts and ends that land near a reference boundary).
	seg := make([]int, n) // segment index per cue, -1 dropped
	var segCand []int
	for i, k := range path {
		if k < 0 {
			seg[i] = -1
			continue
		}
		if len(segCand) == 0 || segCand[len(segCand)-1] != k || (i > 0 && path[i-1] < 0) {
			segCand = append(segCand, k)
		}
		seg[i] = len(segCand) - 1
	}
	var ax, ay, aw []float64
	var ag []int
	for i, c := range xs {
		g := seg[i]
		if g < 0 {
			continue
		}
		d := b + cands[segCand[g]]
		s, e := c.s+a*c.s+d, c.e+a*c.e+d
		j, ds := rx.nearestStart(s)
		w := 1 / similarity(&sig[i], &rx.sig[j])
		if ds < anchorTol {
			ax, ay, aw, ag = append(ax, c.s), append(ay, rx.cues[j].s), append(aw, w), append(ag, g)
		}
		if de := rx.nearestEnd(e); math.Abs(de) < anchorTol {
			ax, ay, aw, ag = append(ax, c.e), append(ay, e+de), append(aw, 1), append(ag, g)
		}
	}
	bs := make([]float64, len(segCand))
	for g, k := range segCand {
		bs[g] = b + cands[k]
	}
	alpha, bs, fw := fitSegments(ax, ay, aw, ag, a, bs, 0.5)
	// Neighbouring segments that ended up at (nearly) one offset are one
	// segment: the Viterbi pass followed a drift in steps. Merge them and
	// fit again.
	for {
		g := 1
		for g < len(bs) && math.Abs(bs[g]-bs[g-1]) >= mergeTol {
			g++
		}
		if g >= len(bs) {
			break
		}
		for i := range seg {
			if seg[i] >= g {
				seg[i]--
			}
		}
		for i := range ag {
			if ag[i] >= g {
				ag[i]--
			}
		}
		bs = slices.Delete(bs, g, g+1)
		alpha, bs, fw = fitSegments(ax, ay, aw, ag, a, bs, 0.5)
	}
	if math.Abs(alpha) > maxSlope {
		alpha = a
	}
	ratio := r0 * (1 + alpha)
	// Snap to the nearest known ratio when that is unambiguous; then refit
	// the offsets with it.
	tmax := ts[n-1].e
	if rs := snapRatio(ratio, tmax); rs != ratio {
		ratio = rs
		for g := range bs {
			var sw, sum float64
			for i := range ax {
				if ag[i] == g && fw[i] > 0 {
					sw += fw[i]
					sum += fw[i] * (ay[i] - rs*ax[i]/r0)
				}
			}
			if sw > 0 {
				bs[g] = sum / sw
			}
		}
	}

	// 5. Apply and score.
	res := Result{Ratio: ratio, Dropped: len(subIn) - n}
	keep := make([]bool, n)
	placed := make([]iv, n)
	lastRef := rx.ends[len(rx.ends)-1]
	for i := range ts {
		g := seg[i]
		if g < 0 {
			res.Dropped++
			continue
		}
		if len(res.Segments) <= g {
			from := time.Duration(0)
			if g > 0 {
				from = dur(ratio * ts[i].s)
			}
			res.Segments = append(res.Segments, Segment{From: from, Offset: dur(bs[g])})
		}
		s, e := ratio*ts[i].s+bs[g], ratio*ts[i].e+bs[g]
		if e <= 0 || s > lastRef+endMargin {
			res.Dropped++
			continue
		}
		keep[i] = true
		placed[i] = iv{s, e}
		res.Cues = append(res.Cues, Cue{Start: max(dur(s), 0), End: dur(e), Text: subIn[order[i]].Text})
	}
	sort.SliceStable(res.Cues, func(i, j int) bool { return res.Cues[i].Start < res.Cues[j].Start })
	res.Score, res.WorstWindow = rx.score(placed, keep, len(subIn)-n)
	return res, keep
}

// snapRatio returns the known ratio nearest the fitted one if using it moves
// the subtitle's end (at tmax seconds) by less than snapTol and by less than
// a quarter of the distance to the next known ratio there; else the fitted
// ratio. On short clips neighbouring ratios are too close to tell apart.
func snapRatio(fitted, tmax float64) float64 {
	best := -1
	for i, r := range ratios {
		if best < 0 || math.Abs(r-fitted) < math.Abs(ratios[best]-fitted) {
			best = i
		}
	}
	gap := math.Inf(1)
	for i, r := range ratios {
		if i != best {
			gap = math.Min(gap, math.Abs(r-ratios[best]))
		}
	}
	if d := math.Abs(ratios[best]-fitted) * tmax; d < snapTol && d < gap*tmax/4 {
		return ratios[best]
	}
	return fitted
}

// sane rejects malformed cues (hours long, or starting days in), which would
// otherwise blow up the search rasters.
func sane(c Cue) bool {
	s, e := secs(c.Start), secs(c.End)
	return s >= -maxOffset && s < maxTime && e-s <= maxCueLen
}

// mapTime applies the correction to one subtitle time.
func (r Result) mapTime(t time.Duration) time.Duration {
	x := dur(r.Ratio * secs(t))
	var off time.Duration
	if len(r.Segments) > 0 {
		off = r.Segments[0].Offset // also before 0
	}
	for _, s := range r.Segments[min(1, len(r.Segments)):] {
		if s.From <= x {
			off = s.Offset
		}
	}
	return x + off
}

func scale(ts []iv, r float64) []iv {
	out := make([]iv, len(ts))
	for i, c := range ts {
		out[i] = iv{c.s * r, c.e * r}
	}
	return out
}

// localOffsets measures the best offset of each window of cues within
// ±maxOffset of the global one.
func localOffsets(rx *refIndex, xs []iv, b0 float64) []window {
	var out []window
	end := xs[len(xs)-1].s
	i0 := 0
	for t := xs[0].s; t <= end; t += windowStep {
		for i0 < len(xs) && xs[i0].s < t {
			i0++
		}
		i1 := i0
		for i1 < len(xs) && xs[i1].s < t+windowLen {
			i1++
		}
		if i1-i0 < minWindowCues {
			continue
		}
		u := union(xs[i0:i1])
		l := length(u)
		if l < 10 {
			continue
		}
		off, ov := rx.bestOffset(u, b0-maxOffset, b0+maxOffset)
		out = append(out, window{x: (xs[i0].s + xs[i1-1].e) / 2, off: off, q: ov / l})
	}
	return out
}

// candidates clusters the windows' offsets relative to the line a·x+b.
// Candidate 0 is always the line itself.
func candidates(wins []window, a, b float64) []float64 {
	type pt struct{ d, q float64 }
	var pts []pt
	for _, w := range wins {
		if w.q >= minQuality {
			pts = append(pts, pt{w.off - (a*w.x + b), w.q})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].d < pts[j].d })
	type cluster struct{ sum, w, first float64 }
	var cs []cluster
	for _, p := range pts {
		if n := len(cs); n > 0 && p.d-cs[n-1].first <= 2*clusterTol {
			cs[n-1].sum += p.d * p.q
			cs[n-1].w += p.q
			continue
		}
		cs = append(cs, cluster{p.d * p.q, p.q, p.d})
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].w > cs[j].w })
	out := []float64{0}
	for _, c := range cs {
		d := c.sum / c.w
		if math.Abs(d) < clusterTol {
			continue
		}
		if len(out) == maxCands {
			break
		}
		out = append(out, d)
	}
	return out
}

// cueCost is how badly a cue placed at [s, e] fits the reference, 0–1.
func (rx *refIndex) cueCost(s, e float64, sig *signals) float64 {
	if !rx.overlaps(s, e) {
		return 1
	}
	j, ds := rx.nearestStart(s)
	de := math.Abs(rx.nearestEnd(e))
	c := 0.5*ramp(math.Min(ds, de), 0.2, 0.8) + 0.5*ramp(math.Max(ds, de), 0.2, 0.8)
	if ds < 0.8 {
		c *= similarity(sig, &rx.sig[j])
	}
	return c
}

// viterbi assigns each cue a candidate offset or -1 (dropped). A segment
// is a run of cues with one candidate; there are at most maxSeg. Dropped
// runs only sit between two segments with different offsets (a cut scene
// always comes with a jump).
func viterbi(cost []float64, n, nc int, enabled []bool, maxSeg int, split float64) []int {
	// state = (k segments used − 1, candidate, dropping)
	ns := maxSeg * nc * 2
	idx := func(k, c, d int) int { return (k*nc+c)*2 + d }
	inf := math.Inf(1)
	prev, cur := make([]float64, ns), make([]float64, ns)
	back := make([]int32, n*ns)
	for s := range prev {
		prev[s] = inf
	}
	for c := 0; c < nc; c++ {
		if enabled[c] {
			prev[idx(0, c, 0)] = cost[c]
		}
	}
	for i := 1; i < n; i++ {
		for s := range cur {
			cur[s] = inf
		}
		bk := back[i*ns : (i+1)*ns]
		for k := 0; k < maxSeg; k++ {
			for c := 0; c < nc; c++ {
				if !enabled[c] {
					continue
				}
				// Stay in segment.
				st := idx(k, c, 0)
				best, from := prev[st], st
				// Jump from another offset (directly or after a dropped run).
				if k > 0 {
					for c2 := 0; c2 < nc; c2++ {
						if c2 == c {
							continue
						}
						for d := 0; d < 2; d++ {
							if v := prev[idx(k-1, c2, d)] + split; v < best {
								best, from = v, idx(k-1, c2, d)
							}
						}
					}
				}
				cur[st], bk[st] = best+cost[i*nc+c], int32(from)
				// Dropping: continue a dropped run or start one.
				sd := idx(k, c, 1)
				best, from = prev[sd], sd
				if v := prev[st] + dropPenalty; v < best {
					best, from = v, st
				}
				cur[sd], bk[sd] = best+dropCost, int32(from)
			}
		}
		prev, cur = cur, prev
	}
	bestS, best := 0, inf
	for k := 0; k < maxSeg; k++ {
		for c := 0; c < nc; c++ {
			if v := prev[idx(k, c, 0)]; v < best {
				best, bestS = v, idx(k, c, 0)
			}
		}
	}
	path := make([]int, n)
	s := bestS
	for i := n - 1; i >= 0; i-- {
		if s%2 == 1 {
			path[i] = -1
		} else {
			path[i] = (s / 2) % nc
		}
		if i > 0 {
			s = int(back[i*ns+s])
		}
	}
	return path
}

// weakestSegment returns the candidate offset whose best segment has the
// fewest well-placed cues, if that is below minAnchors and there is more than
// one segment; else -1. A candidate with one strong segment stays, even if it
// returns briefly elsewhere.
func weakestSegment(path []int, cost []float64, nc int) int {
	good := make([]int, nc) // best run per candidate
	runs, run, cand := 0, 0, -1
	for i, k := range path {
		if k != cand || (i > 0 && path[i-1] < 0) {
			if cand >= 0 {
				good[cand] = max(good[cand], run)
			}
			cand, run = k, 0
			if k >= 0 {
				runs++
			}
		}
		if k >= 0 && cost[i*nc+k] < 0.3 {
			run++
		}
	}
	if cand >= 0 {
		good[cand] = max(good[cand], run)
	}
	if runs < 2 {
		return -1
	}
	used := make([]bool, nc)
	for _, k := range path {
		if k >= 0 {
			used[k] = true
		}
	}
	weak := -1
	for k := range good {
		if used[k] && good[k] < minAnchors && (weak < 0 || good[k] < good[weak]) {
			weak = k
		}
	}
	return weak
}

// fitSegments fits y = (1+α)·x + β_g robustly (iteratively reweighted least
// squares with Tukey's biweight, cutoff c seconds): one slope correction α
// shared by all segments, one intercept per segment. It returns α, the β_g
// and the final weights. With too little spread in x the slope stays α0.
func fitSegments(x, y, w []float64, g []int, a0 float64, b0 []float64, c float64) (float64, []float64, []float64) {
	a, b := a0, slices.Clone(b0)
	fw := make([]float64, len(x))
	ng := len(b)
	for it := 0; it < 12; it++ {
		for i := range x {
			r := y[i] - (x[i] + a*x[i] + b[g[i]])
			if u := r / c; math.Abs(u) < 1 {
				fw[i] = w[i] * (1 - u*u) * (1 - u*u)
			} else {
				fw[i] = 0
			}
		}
		sw, sx, sy := make([]float64, ng), make([]float64, ng), make([]float64, ng)
		for i := range x {
			sw[g[i]] += fw[i]
			sx[g[i]] += fw[i] * x[i]
			sy[g[i]] += fw[i] * (y[i] - x[i])
		}
		var sxx, sxy, tw float64
		for i := range x {
			k := g[i]
			if sw[k] == 0 {
				continue
			}
			dx := x[i] - sx[k]/sw[k]
			sxx += fw[i] * dx * dx
			sxy += fw[i] * dx * (y[i] - x[i] - sy[k]/sw[k])
			tw += fw[i]
		}
		if tw > 0 && sxx/tw > 100*100 {
			a = sxy / sxx
		}
		for k := range b {
			if sw[k] > 0 {
				b[k] = (sy[k] - a*sx[k]) / sw[k]
			}
		}
	}
	return a, b, fw
}
