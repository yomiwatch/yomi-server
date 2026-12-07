package subsync

import (
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// signals are the parts of a cue that survive translation.
type signals struct {
	digits   []string
	names    []string // capitalised words that do not start a sentence, lower-cased
	question bool
	exclaim  bool
	music    bool
	italic   bool
	lines    int
}

var (
	tagRe   = regexp.MustCompile(`<[^>]*>|\{[^}]*\}`)
	digitRe = regexp.MustCompile(`\d+`)
)

func extractSignals(text string) signals {
	var s signals
	low := strings.ToLower(text)
	s.italic = strings.Contains(low, "<i>")
	s.music = strings.ContainsAny(text, "♪♫#")
	plain := tagRe.ReplaceAllString(text, "")
	s.lines = strings.Count(strings.TrimSpace(plain), "\n") + 1
	s.question = strings.ContainsAny(plain, "?¿")
	s.exclaim = strings.ContainsAny(plain, "!¡")
	s.digits = digitRe.FindAllString(plain, -1)
	sentenceStart := true
	for _, line := range strings.Split(plain, "\n") {
		sentenceStart = true
		for _, tok := range strings.Fields(line) {
			word := strings.TrimFunc(tok, func(r rune) bool { return !unicode.IsLetter(r) })
			first, _ := utf8.DecodeRuneInString(word)
			if !sentenceStart && utf8.RuneCountInString(word) >= 3 && unicode.IsUpper(first) {
				s.names = append(s.names, strings.ToLower(word))
			}
			if word != "" {
				sentenceStart = false
			}
			if strings.HasPrefix(tok, "-") && word == "" {
				sentenceStart = true
			}
			if strings.ContainsAny(tok[len(tok)-1:], ".?!:") {
				sentenceStart = true
			}
		}
	}
	return s
}

func shares(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// similarity is a cost multiplier in (0, 1]: lower when two cues share
// signals that survive translation, 1 when nothing is known.
func similarity(a, b *signals) float64 {
	f := 1.0
	if shares(a.digits, b.digits) {
		f *= 0.5
	}
	if shares(a.names, b.names) {
		f *= 0.6
	}
	if a.music && b.music {
		f *= 0.6
	}
	if a.question && b.question {
		f *= 0.85
	}
	if a.exclaim && b.exclaim {
		f *= 0.9
	}
	if a.italic && b.italic {
		f *= 0.85
	}
	if a.lines > 1 && a.lines == b.lines {
		f *= 0.9
	}
	return math.Max(f, 0.25)
}

// ramp maps a timing error in seconds to a cost in [0, 1]: free up to lo,
// full at hi.
func ramp(d, lo, hi float64) float64 {
	return math.Min(1, math.Max(0, (d-lo)/(hi-lo)))
}

// Shifts for the chance baseline: where the subtitle would score if it were
// placed this far off. Spread so no single rhythm in the film dominates.
var nullShifts = []float64{-120, -103, -87, -70, -53, -37, -20, 20, 37, 53, 70, 87, 103, 120}

const (
	hitLo = 0.2 // s, boundary errors up to this count fully
	hitHi = 1.0 // s, from this on not at all
)

// hit is how well a cue placed at [s, e] lands on the reference, 0–1: it
// must overlap a reference cue; its start and its end each count half, by
// the distance to the nearest reference start and end.
func (rx *refIndex) hit(s, e float64) float64 {
	if !rx.overlaps(s, e) {
		return 0
	}
	_, ds := rx.nearestStart(s)
	de := math.Abs(rx.nearestEnd(e))
	return 0.5*(1-ramp(ds, hitLo, hitHi)) + 0.5*(1-ramp(de, hitLo, hitHi))
}

// score returns the chance-corrected score of the placed cues (keep false =
// dropped, a miss) plus dropped cues not in the lists, and the worst score
// over windows of about a tenth of the cues. Chance-corrected means
// (S − N)/(1 − N), with S the mean hit and N the mean hit of the same cues
// shifted by the nullShifts.
func (rx *refIndex) score(placed []iv, keep []bool, extra int) (float64, float64) {
	n := len(placed)
	hit, null := make([]float64, n), make([]float64, n)
	sumNull, kept := 0.0, 0
	for i, c := range placed {
		if !keep[i] {
			continue
		}
		hit[i] = rx.hit(c.s, c.e)
		for _, d := range nullShifts {
			null[i] += rx.hit(c.s+d, c.e+d)
		}
		null[i] /= float64(len(nullShifts))
		sumNull += null[i]
		kept++
	}
	if kept == 0 {
		return 0, 0
	}
	meanNull := sumNull / float64(kept)
	for i := range null {
		if !keep[i] {
			null[i] = meanNull
		}
	}
	kappa := func(lo, hi, extra int) float64 {
		var sh, sn float64
		for i := lo; i < hi; i++ {
			sh += hit[i]
			sn += null[i]
		}
		cnt := float64(hi - lo + extra)
		sn += float64(extra) * meanNull
		S, N := sh/cnt, sn/cnt
		if N >= 1 {
			return 0
		}
		return (S - N) / (1 - N)
	}
	score := kappa(0, n, extra)
	w := min(max(minCues, n/10), n)
	step := max(1, w/2)
	worst := math.Inf(1)
	for lo := 0; ; lo += step {
		lo = min(lo, n-w)
		worst = math.Min(worst, kappa(lo, lo+w, 0))
		if lo+w >= n {
			break
		}
	}
	return score, worst
}
