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

// score is the share of subtitle cues that land on a reference cue after
// correction, each weighted by how close its nearest start or end is to a
// reference boundary. Dropped cues count as misses.
func (rx *refIndex) score(cs []iv, total int) float64 {
	if total == 0 {
		return 0
	}
	sum := 0.0
	for _, c := range cs {
		if !rx.overlaps(c.s, c.e) {
			continue
		}
		_, ds := rx.nearestStart(c.s)
		de := math.Abs(rx.nearestEnd(c.e))
		sum += 1 - ramp(math.Min(ds, de), 0.15, 0.75)
	}
	return sum / float64(total)
}
