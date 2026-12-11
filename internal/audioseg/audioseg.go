// Package audioseg finds the intro, recap and credits of the episodes of a
// season by comparing their audio fingerprints: what repeats across episodes
// near the start is the intro, near the end the credits; clips of earlier
// episodes before the intro are the recap.
package audioseg

import (
	"math"
	"sort"

	"github.com/yomiwatch/yomi-server/internal/fingerprint"
	"github.com/yomiwatch/yomi-server/internal/segments"
)

// step is the length of one fingerprint value in seconds.
const step = fingerprint.Step

const (
	maxBitDiff = 6 // values match when at most this many of 32 bits differ
	maxGap     = 5 // non-matching values in a row a run may contain

	windowShare = 0.25 // intro and credits windows: this share of the episode…
	windowMaxS  = 600  // …but at most this long

	introMinS   = 15
	introMaxS   = 150
	creditsMinS = 15

	agreeS         = 3  // matches agree when start and end are this close
	certainMatches = 2  // other episodes that must agree for a certain segment
	toEndS         = 30 // credits ending this close to the end run to the end

	partnersEachSide = 2 // episodes before and after one is compared with

	// Silence, a black screen or a steady hum gives near-constant values that
	// match at any offset. A run is dropped when more than maxSelfSimilar of
	// its values match the value selfLag values (about 1 s) later.
	selfLag        = 8
	maxSelfSimilar = 0.5

	// Recap: clips of the previous recapPartners episodes before the intro.
	// The recap ends at a certain audio intro of this pass, else the stored
	// Intro, else an unsure audio intro, else the end of the intro window.
	// The intro is known (a certain recap possible) only for the first two.
	// Clips at the same position in an earlier episode as here (within
	// agreeS), or at the same position in sameAtMatches earlier episodes,
	// are repeated material (theme, sting, bumper) and dropped. Reused
	// score music gives scattered short clips: the clips form clusters
	// (more than clusterGapS between clips ends one), and the recap is the
	// cluster with the most clip seconds; outside recapMinS-recapMaxS
	// there is no recap at all.
	recapPartners = 2
	recapClipMinS = 3   // shorter matches are no clip
	clusterGapS   = 20  // a longer gap between clips ends a cluster
	voiceOverS    = 10  // a cluster whose first clip starts this close to 0 starts at 0
	recapCoverage = 0.5 // share of the recap the clips must cover for a certain recap
	recapMinS     = 15  // a shorter recap is none
	recapMaxS     = 300 // a longer recap is none
	insideShare   = 0.5 // a clip with this share inside earlier segments is dropped
	sameAtMatches = 2   // earlier episodes with a clip at the same position: repeated material
)

// onCompare, when set, is called for every pair of episodes compared (tests).
var onCompare func(a, b int64)

// Span is a stretch of an episode, in seconds from its start.
type Span struct{ StartS, EndS float64 }

// Episode is one episode file to analyse: its audio fingerprint and what
// other sources already hold of it.
type Episode struct {
	FileID    int64
	DurationS float64
	Print     []uint32 // nil: no audio; the episode gets nothing and is no partner
	Intro     *Span    // stored intro of another source: bounds the recap and makes it known
	Skip      []Span   // stored intro, recap, credits (to the end) and preview: no recap source
}

// found holds, per episode of the season, the matches its partners gave.
type found struct {
	intro, credits [][]Span
}

// Analyse gives the audio segments per file id of season (in episode
// order); before is the last episode of the previous season or nil.
// A file id missing from the map, or with no segments, found nothing.
func Analyse(season []Episode, before *Episode) map[int64][]segments.Segment {
	var withAudio []int
	for i, ep := range season {
		if len(ep.Print) > 0 {
			withAudio = append(withAudio, i)
		}
	}
	f := found{intro: make([][]Span, len(season)), credits: make([][]Span, len(season))}
	// Each episode with its next partners: every episode ends up compared
	// with at most partnersEachSide before and after it.
	for k, i := range withAudio {
		for _, j := range withAudio[k+1 : min(k+1+partnersEachSide, len(withAudio))] {
			f.compare(season, i, j)
		}
	}

	// The episodes before each one, oldest first, with what they hold. Only
	// episodes with audio: the recap partners are the previous 2 with audio.
	var prev []earlier
	if before != nil && len(before.Print) > 0 {
		prev = append(prev, earlier{*before, merged(before.Skip)})
	}
	out := map[int64][]segments.Segment{}
	for _, i := range withAudio {
		ep := season[i]
		var segs []segments.Segment
		bound, known := ep.Intro, ep.Intro != nil
		if s, ok := introOf(f.intro[i]); ok {
			segs = append(segs, s)
			if s.Certain || bound == nil {
				bound = &Span{s.StartS, *s.EndS}
				known = known || s.Certain
			}
		}
		if s, ok := recapOf(ep, bound, known, prev[max(0, len(prev)-recapPartners):]); ok {
			segs = append(segs, s)
		}
		if s, ok := creditsOf(f.credits[i], duration(ep)); ok {
			segs = append(segs, s)
		}
		if len(segs) > 0 {
			out[ep.FileID] = segs
		}
		prev = append(prev, earlier{ep, taken(ep, segs)})
	}
	return out
}

// earlier is an episode before the one analysed, with its intro, recap and
// credits: audio's of this pass and those of other sources.
type earlier struct {
	ep    Episode
	taken []Span
}

// taken gives the spans of ep held by other sources and by segs, merged:
// sorted and not overlapping. Credits run to the end of the file: a "next
// time" preview after them holds the next episode's audio, no recap.
func taken(ep Episode, segs []segments.Segment) []Span {
	all := append([]Span(nil), ep.Skip...)
	for _, s := range segs {
		end := duration(ep)
		if s.EndS != nil && s.Kind != segments.KindCredits {
			end = *s.EndS
		}
		all = append(all, Span{s.StartS, end})
	}
	return merged(all)
}

// merged gives the union of spans, sorted and not overlapping.
func merged(spans []Span) []Span {
	sorted := append([]Span(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].StartS < sorted[j].StartS })
	var out []Span
	for _, s := range sorted {
		if n := len(out); n > 0 && s.StartS <= out[n-1].EndS {
			out[n-1].EndS = max(out[n-1].EndS, s.EndS)
		} else {
			out = append(out, s)
		}
	}
	return out
}

// clip is a run of the recap stretch of an episode and the print of
// partner p.
type clip struct {
	run
	p int
}

// recapOf finds the recap of ep before intro (the intro window when nil):
// clips of the earlier episodes, without the repeated material. known: the
// intro is certain, so the recap can be.
func recapOf(ep Episode, intro *Span, known bool, partners []earlier) (segments.Segment, bool) {
	endS := windowS(ep)
	if intro != nil {
		endS = intro.StartS
	}
	stretch := ep.Print[:index(ep, endS)]
	minLen := int(math.Ceil(recapClipMinS / step))
	if len(stretch) < minLen {
		return segments.Segment{}, false
	}
	var all []clip
	for p, e := range partners {
		for _, r := range runs(stretch, e.ep.Print, minLen) {
			if !flat(stretch, e.ep.Print, r) {
				all = append(all, clip{r, p})
			}
		}
	}
	var spans []Span
	for _, c := range all {
		if !repeated(c, all) && !inside(span(c.b, c.n), partners[c.p].taken) {
			spans = append(spans, span(c.a, c.n))
		}
	}
	if len(spans) == 0 {
		return segments.Segment{}, false
	}
	c := densest(merged(spans))
	start, end, covered := c[0].StartS, c[len(c)-1].EndS, 0.0
	for _, s := range c {
		covered += s.EndS - s.StartS
	}
	if start <= voiceOverS {
		start = 0
	}
	if end-start < recapMinS || end-start > recapMaxS {
		return segments.Segment{}, false
	}
	return segments.Segment{
		Kind: segments.KindRecap, StartS: start, EndS: &end,
		Certain: covered >= recapCoverage*(end-start) && known,
		Source:  segments.SourceAudio,
	}, true
}

// densest splits clips (merged, not empty) into clusters where a gap of
// more than clusterGapS lies between clips, and gives the cluster with the
// most clip seconds (the first on a tie).
func densest(clips []Span) []Span {
	var best []Span
	bestS := -1.0
	for i := 0; i < len(clips); {
		j, sum := i, 0.0
		for ; j < len(clips) && (j == i || clips[j].StartS-clips[j-1].EndS <= clusterGapS); j++ {
			sum += clips[j].EndS - clips[j].StartS
		}
		if sum > bestS {
			best, bestS = clips[i:j], sum
		}
		i = j
	}
	return best
}

// repeated reports whether clip c is repeated material (a theme, a sting, a
// "Previously on" bumper): it sits at the same position in its earlier
// episode as here, or it matches sameAtMatches earlier episodes at the same
// position (the clips overlap here and their offsets agree within agreeS).
func repeated(c clip, all []clip) bool {
	if math.Abs(float64(c.b-c.a))*step <= agreeS {
		return true
	}
	seen := map[int]bool{c.p: true}
	for _, o := range all {
		if !seen[o.p] && c.a < o.a+o.n && o.a < c.a+c.n &&
			math.Abs(float64((c.b-c.a)-(o.b-o.a)))*step <= agreeS {
			seen[o.p] = true
		}
	}
	return len(seen) >= sameAtMatches
}

// inside reports whether at least insideShare of s lies in spans (merged).
func inside(s Span, spans []Span) bool {
	in := 0.0
	for _, o := range spans {
		in += max(0, min(s.EndS, o.EndS)-max(s.StartS, o.StartS))
	}
	return in >= insideShare*(s.EndS-s.StartS)
}

// compare matches the intro windows and the credits windows of episodes i
// and j, and keeps for both the longest match of a sane length that is not
// silence.
func (f *found) compare(season []Episode, i, j int) {
	a, b := season[i], season[j]
	if onCompare != nil {
		onCompare(a.FileID, b.FileID)
	}

	wa, _ := introWindow(a)
	wb, _ := introWindow(b)
	if r, ok := sane(wa, wb, introMinS, introMaxS); ok {
		f.intro[i] = append(f.intro[i], span(r.a, r.n))
		f.intro[j] = append(f.intro[j], span(r.b, r.n))
	}

	wa, oa := creditsWindow(a)
	wb, ob := creditsWindow(b)
	if r, ok := sane(wa, wb, creditsMinS, math.Inf(1)); ok {
		f.credits[i] = append(f.credits[i], span(oa+r.a, r.n))
		f.credits[j] = append(f.credits[j], span(ob+r.b, r.n))
	}
}

// sane gives the longest run of a and b from minS to maxS seconds long that
// is not flat (silence); false when there is none.
func sane(a, b []uint32, minS, maxS float64) (run, bool) {
	for _, r := range runs(a, b, int(math.Ceil(minS/step))) {
		if float64(r.n)*step <= maxS && !flat(a, b, r) {
			return r, true
		}
	}
	return run{}, false
}

func introOf(matches []Span) (segments.Segment, bool) {
	s, n := agreed(matches)
	if n == 0 {
		return segments.Segment{}, false
	}
	end := s.EndS
	return segments.Segment{
		Kind: segments.KindIntro, StartS: s.StartS, EndS: &end,
		Certain: n >= certainMatches, Source: segments.SourceAudio,
	}, true
}

// creditsOf gives the credits: to the end of the file (EndS nil) when the
// match ends within toEndS of it, and certain only then.
func creditsOf(matches []Span, durS float64) (segments.Segment, bool) {
	s, n := agreed(matches)
	if n == 0 {
		return segments.Segment{}, false
	}
	seg := segments.Segment{Kind: segments.KindCredits, StartS: s.StartS, Source: segments.SourceAudio}
	if durS-s.EndS <= toEndS {
		seg.Certain = n >= certainMatches
	} else {
		end := s.EndS
		seg.EndS = &end
	}
	return seg, true
}

// agreed gives the match most others agree with (start and end within
// agreeS), the longest on a tie, and how many matches agree on it, itself
// included; 0 when there are none.
func agreed(matches []Span) (Span, int) {
	var best Span
	bestN := 0
	for _, m := range matches {
		n := 0
		for _, o := range matches {
			if math.Abs(m.StartS-o.StartS) <= agreeS && math.Abs(m.EndS-o.EndS) <= agreeS {
				n++
			}
		}
		if n > bestN || n == bestN && m.EndS-m.StartS > best.EndS-best.StartS {
			best, bestN = m, n
		}
	}
	return best, bestN
}

func span(at, n int) Span { return Span{float64(at) * step, float64(at+n) * step} }

func duration(ep Episode) float64 {
	if ep.DurationS > 0 {
		return ep.DurationS
	}
	return float64(len(ep.Print)) * step
}

func windowS(ep Episode) float64 { return min(duration(ep)*windowShare, windowMaxS) }

// index gives the value at second s, within the print.
func index(ep Episode, s float64) int {
	return max(0, min(len(ep.Print), int(s/step)))
}

// introWindow gives the print of the start of the episode, and its offset (0).
func introWindow(ep Episode) ([]uint32, int) {
	return ep.Print[:index(ep, windowS(ep))], 0
}

// creditsWindow gives the print of the end of the episode, and its offset.
func creditsWindow(ep Episode) ([]uint32, int) {
	lo := index(ep, duration(ep)-windowS(ep))
	return ep.Print[lo:], lo
}
