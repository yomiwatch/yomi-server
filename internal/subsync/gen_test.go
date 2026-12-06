package subsync

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Synthetic test material: a reference subtitle with realistic timing
// (dialogue bursts and silences, cues of 1–6 s) and a "translation" that keeps
// the timing but changes the words, keeps digits, names, ?/! and ♪ on most
// lines, merges and splits some cues, omits a few and adds a few, then is
// distorted the way a subtitle for another release is (ratio, offset, scenes
// added or cut).

var (
	enWords = strings.Fields("the you what is it that we have to go no yes don't know right now here there come on think want just get this was can about all okay well where why how really something never always maybe tell look see")
	nlWords = strings.Fields("de het jij wat is dat we hebben moeten gaan nee ja niet weet nu hier daar kom op denk wil gewoon krijg dit was kan over alles oké nou waar waarom hoe echt iets nooit altijd misschien vertel kijk zie")
	names   = strings.Fields("Anna Marcus Lisa Peter Johnson Kowalski Eva Thomas Sarah Daniel Berlin Paris Rotterdam Hendrik Miller")
)

func sec(f float64) time.Duration { return time.Duration(math.Round(f * float64(time.Second))) }

func genText(r *rand.Rand, words []string) string {
	n := 1
	if r.Float64() < 0.35 {
		n = 2
	}
	var lines []string
	for range n {
		k := 2 + r.IntN(6)
		var w []string
		for i := range k {
			word := words[r.IntN(len(words))]
			if i == 0 {
				word = strings.ToUpper(word[:1]) + word[1:]
			}
			w = append(w, word)
			if i > 0 && r.Float64() < 0.06 {
				w = append(w, names[r.IntN(len(names))])
			}
			if r.Float64() < 0.03 {
				w = append(w, strconv.Itoa(r.IntN(2000)))
			}
		}
		end := "."
		switch x := r.Float64(); {
		case x < 0.2:
			end = "?"
		case x < 0.3:
			end = "!"
		}
		lines = append(lines, strings.Join(w, " ")+end)
	}
	t := strings.Join(lines, "\n")
	switch x := r.Float64(); {
	case x < 0.03:
		t = "♪ " + t + " ♪"
	case x < 0.08:
		t = "<i>" + t + "</i>"
	}
	return t
}

// genReference makes a film of about dur with dialogue bursts and silences.
func genReference(seed uint64, dur float64) []Cue {
	r := rand.New(rand.NewPCG(seed, 7))
	var cues []Cue
	t := 2 + r.Float64()*20
	for t < dur {
		burstEnd := t + 20 + r.Float64()*130
		for t < burstEnd && t < dur {
			d := 1 + r.Float64()*r.Float64()*5 + r.Float64()*0.8
			d = math.Min(d, 6)
			cues = append(cues, Cue{sec(t), sec(t + d), genText(r, enWords)})
			gap := 0.08 + r.ExpFloat64()*0.6
			t += d + math.Min(gap, 4)
		}
		t += 3 + r.Float64()*r.Float64()*60
	}
	return cues
}

// translate rewrites the words like a Dutch translation would, keeping digits,
// names, ?, ! and ♪ on most lines.
func translate(r *rand.Rand, text string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		var w []string
		for _, tok := range strings.Fields(line) {
			core := strings.Trim(tok, ".?!♪<>/i")
			keep := false
			if core != "" && (isDigits(core) || isName(core)) && r.Float64() < 0.85 {
				keep = true
			}
			if tok == "♪" {
				w = append(w, tok)
				continue
			}
			if keep {
				w = append(w, core)
			} else if r.Float64() < 0.9 {
				w = append(w, nlWords[r.IntN(len(nlWords))])
			}
		}
		if len(w) == 0 {
			w = []string{"ja"}
		}
		end := "."
		if strings.ContainsAny(line, "?!") && r.Float64() < 0.9 {
			end = string(line[strings.LastIndexAny(line, "?!")])
		}
		out = append(out, strings.Join(w, " ")+end)
	}
	t := strings.Join(out, "\n")
	if strings.HasPrefix(text, "<i>") {
		t = "<i>" + t + "</i>"
	}
	return t
}

func isName(s string) bool {
	for _, n := range names {
		if n == s {
			return true
		}
	}
	return false
}

// gcue is a generated subtitle cue: u is its time in the release it was made
// for, want the reference (media) time its start belongs at.
type gcue struct {
	us, ue float64
	want   float64
	text   string
	extra  bool // belongs to a scene the video does not have
}

type transOpts struct {
	jitter       float64 // ± seconds on each start and end
	merge, split float64
	omit, add    float64
}

var cleanTrans = transOpts{jitter: 0.02, merge: 0.06, split: 0.06, omit: 0.02, add: 0.01}

func translateCues(seed uint64, ref []Cue, o transOpts) []gcue {
	r := rand.New(rand.NewPCG(seed, 11))
	var out []gcue
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		s, e := c.Start.Seconds(), c.End.Seconds()
		text := translate(r, c.Text)
		switch x := r.Float64(); {
		case x < o.omit:
			continue
		case x < o.omit+o.merge && i+1 < len(ref) && ref[i+1].Start.Seconds()-e < 0.8 && ref[i+1].End.Seconds()-s < 7:
			i++
			e = ref[i].End.Seconds()
			text += "\n" + translate(r, ref[i].Text)
		case x < o.omit+o.merge+o.split && e-s > 2.5:
			mid := s + (e-s)*(0.4+0.2*r.Float64())
			js, je := r.Float64()*2-1, r.Float64()*2-1
			out = append(out, gcue{us: s + js*o.jitter, ue: mid - 0.05, text: text})
			s = mid + 0.05 + je*o.jitter
			text = translate(r, c.Text)
		}
		if r.Float64() < o.add {
			out = append(out, gcue{us: e + 0.1, ue: e + 0.9, text: "(" + nlWords[r.IntN(len(nlWords))] + ")"})
		}
		js, je := r.Float64()*2-1, r.Float64()*2-1
		out = append(out, gcue{us: s + js*o.jitter, ue: e + je*o.jitter, text: text})
	}
	for i := range out {
		out[i].want = out[i].us
	}
	sort.Slice(out, func(i, j int) bool { return out[i].us < out[j].us })
	return out
}

// cutFromRelease: the subtitle's release lacks the scene [at, at+d) of the
// video (the video has an extra scene): its cues go, later cues move up.
func cutFromRelease(cs []gcue, at, d float64) []gcue {
	var out []gcue
	for _, c := range cs {
		switch {
		case c.us >= at && c.us < at+d:
			continue
		case c.us >= at+d:
			c.us -= d
			c.ue -= d
		}
		out = append(out, c)
	}
	return out
}

// addToRelease: the subtitle's release has an extra scene of d seconds at
// "at" that the video lacks, with n lines of dialogue.
func addToRelease(seed uint64, cs []gcue, at, d float64, n int) []gcue {
	r := rand.New(rand.NewPCG(seed, 13))
	var out []gcue
	for _, c := range cs {
		if c.us >= at {
			c.us += d
			c.ue += d
		}
		out = append(out, c)
	}
	step := (d - 1) / float64(n)
	for i := range n {
		s := at + 0.5 + float64(i)*step
		out = append(out, gcue{us: s, ue: s + step*0.8, text: translate(r, genText(r, enWords)), extra: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].us < out[j].us })
	return out
}

// release maps release time to the downloaded file's time: t = (u − offset)/ratio,
// i.e. the correct fix is ratio·t + offset.
func release(cs []gcue, ratio, offset float64) []Cue {
	out := make([]Cue, len(cs))
	for i, c := range cs {
		out[i] = Cue{sec((c.us - offset) / ratio), sec((c.ue - offset) / ratio), c.text}
	}
	return out
}

// genDense is sitcom-like: nearly continuous dialogue, few pauses.
func genDense(seed uint64, dur float64) []Cue {
	r := rand.New(rand.NewPCG(seed, 99))
	var cues []Cue
	t := 1.0
	for t < dur {
		d := 1 + r.Float64()*2.5
		cues = append(cues, Cue{sec(t), sec(t + d), genText(r, enWords)})
		t += d + 0.1 + r.ExpFloat64()*0.3
		if r.Float64() < 0.02 {
			t += 2 + r.Float64()*6
		}
	}
	return cues
}

// sparse keeps about share of the cues, like a forced track.
func sparse(cs []Cue, share float64, seed uint64) []Cue {
	r := rand.New(rand.NewPCG(seed, 17))
	var out []Cue
	for _, c := range cs {
		if r.Float64() < share {
			out = append(out, c)
		}
	}
	return out
}

// splice takes a's cues before at and b's from at on.
func splice(a, b []Cue, at float64) []Cue {
	var out []Cue
	for _, c := range a {
		if c.Start < sec(at) {
			out = append(out, c)
		}
	}
	for _, c := range b {
		if c.Start >= sec(at) {
			out = append(out, c)
		}
	}
	return out
}

// shiftAfter moves the cues from at on by d seconds.
func shiftAfter(cs []Cue, at, d float64) []Cue {
	out := slices.Clone(cs)
	for i := range out {
		if out[i].Start > sec(at) {
			out[i].Start += sec(d)
			out[i].End += sec(d)
		}
	}
	return out
}

// retime moves starts by up to ±js and ends by up to ±2·js, like a
// translator re-timing for reading speed.
func retime(cs []Cue, js float64, seed uint64) []Cue {
	r := rand.New(rand.NewPCG(seed, 19))
	out := slices.Clone(cs)
	for i := range out {
		out[i].Start += sec((r.Float64()*2 - 1) * js)
		out[i].End += sec((r.Float64()*2 - 1) * js * 2)
		out[i].End = max(out[i].End, out[i].Start+sec(0.3))
	}
	return out
}
