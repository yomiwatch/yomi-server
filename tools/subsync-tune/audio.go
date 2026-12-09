package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

const ntsc = 24000.0 / 1001

// variants of each video's subtitle aligned against its speech: times
// become k·t + d.
var variants = []struct {
	suffix string
	k, d   float64
}{
	{"", 1, 0},
	{"+3.7s", 1, 3.7},
	{"-8s", 1, -8},
	{"@25/23.976", 25 / ntsc, 0},
	{"@23.976/25", ntsc / 25, 0},
}

// reachable reports whether ratio r is one AlignAudio tries (the frame-rate
// changes of subsync's ratio list).
func reachable(r float64) bool {
	for _, x := range []float64{1, 25 / ntsc, ntsc / 25, 24 / ntsc, ntsc / 24, 25.0 / 24, 24.0 / 25} {
		if math.Abs(r-x) < 1e-4 {
			return true
		}
	}
	return false
}

// partials are the partial-match variants of each video's reference: from
// share of its cues on, shifted by d seconds.
var partials = []struct{ share, d float64 }{
	{0.3, 6}, {0.3, -6}, {0.5, 6}, {0.5, -6}, {0.7, 6}, {0.7, -6},
}

// smalls are partial variants whose wrong part is only 10 or 20% (the fit
// follows the rest): reported, not required to be rejected.
var smalls = []struct{ share, d float64 }{
	{0.1, 6}, {0.1, -6}, {0.2, 6}, {0.2, -6}, {0.8, 6}, {0.8, -6}, {0.9, 6}, {0.9, -6},
}

// shiftFrom shifts the cues from share of them on by d seconds.
func shiftFrom(cs []subsync.Cue, share, d float64) []subsync.Cue {
	out := slices.Clone(cs)
	for i := int(share * float64(len(cs))); i < len(out); i++ {
		out[i].Start += secs(d)
		out[i].End += secs(d)
	}
	return out
}

// video is one <name> with a reference, a subtitle and its speech.
type video struct {
	name     string
	ref, sub []subsync.Cue
	speech   []subsync.Interval
	truth    *subsync.Result // Align(ref, sub), nil when it failed
}

// audioRow is one AlignAudio run.
type audioRow struct {
	name, kind string // kind: right, cross, partial or small
	res        subsync.Result
	ch         subsync.AudioChecks
	err        error
	errMs      float64 // median offset error against the truth (right pairs), NaN if none
}

func (r audioRow) measured() bool {
	return r.err == nil || errors.Is(r.err, subsync.ErrAudioInconclusive)
}

func (r audioRow) status() string {
	switch {
	case r.err == nil:
		return "ok"
	case errors.Is(r.err, subsync.ErrAudioInconclusive):
		return "REJECTED"
	}
	return strings.ReplaceAll(r.err.Error(), " ", "_")
}

// runAudio aligns subtitles against the speech in <name>.speech.json.
func runAudio(dir string, o subsync.AudioOptions, stdout, stderr io.Writer) int {
	pairs, err := findPairs(dir)
	if err != nil {
		fmt.Fprintln(stderr, "subsync-tune:", err)
		return 1
	}
	var vids []*video
	for _, p := range pairs {
		sp, err := loadSpeech(filepath.Join(dir, p.name+".speech.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		ref, err1 := load(p.ref)
		sub, err2 := load(p.sub)
		if err := errors.Join(err, err1, err2); err != nil {
			fmt.Fprintf(stdout, "%-40s error: %v\n", p.name, err)
			continue
		}
		v := &video{name: p.name, ref: ref, sub: sub, speech: sp}
		if t, err := subsync.Align(ref, sub, subsync.DefaultOptions()); err == nil {
			v.truth = &t
		}
		vids = append(vids, v)
	}
	if len(vids) == 0 {
		fmt.Fprintln(stderr, "subsync-tune: no <name>.ref.<ext> + <name>.sub.<ext> + <name>.speech.json found")
		return 1
	}

	fmt.Fprintln(stdout, "ground truth: Align(reference, subtitle)")
	for _, v := range vids {
		if v.truth == nil {
			fmt.Fprintf(stdout, "%-40s truth  none (Align failed): no right pairs\n", v.name)
			continue
		}
		var segs []string
		for _, s := range v.truth.Segments {
			segs = append(segs, fmt.Sprintf("%s:%+.3fs", s.From.Truncate(time.Second), s.Offset.Seconds()))
		}
		fmt.Fprintf(stdout, "%-40s truth  ratio %.6f score %.3f %s\n", v.name, v.truth.Ratio, v.truth.Score, strings.Join(segs, " "))
	}

	fmt.Fprintln(stdout)
	var jobs []func() audioRow
	for _, v := range vids {
		if v.truth == nil {
			continue
		}
		for _, va := range variants {
			if !reachable(v.truth.Ratio / va.k) {
				fmt.Fprintf(stdout, "%-40s skipped: ratio %.6f out of reach\n", v.name+va.suffix, v.truth.Ratio/va.k)
				continue
			}
			jobs = append(jobs, func() audioRow {
				sub := transform(v.sub, va.k, va.d)
				res, ch, err := subsync.AlignAudioChecks(v.speech, sub, o)
				r := audioRow{name: v.name + va.suffix, kind: "right", res: res, ch: ch, err: err, errMs: math.NaN()}
				if r.measured() {
					r.errMs = offsetError(*v.truth, res, sub, va.k, va.d)
				}
				return r
			})
		}
	}
	for _, v := range vids {
		// The embedded track as it is, in sync with its own audio (as far as
		// the reference is).
		jobs = append(jobs, func() audioRow {
			res, ch, err := subsync.AlignAudioChecks(v.speech, v.ref, o)
			r := audioRow{name: v.name + ".ref", kind: "right", res: res, ch: ch, err: err, errMs: math.NaN()}
			if r.measured() {
				r.errMs = offsetError(subsync.Result{Ratio: 1, Segments: []subsync.Segment{{}}}, res, v.ref, 1, 0)
			}
			return r
		})
		for _, set := range []struct {
			kind string
			ps   []struct{ share, d float64 }
		}{{"partial", partials}, {"small", smalls}} {
			kind := set.kind
			for _, p := range set.ps {
				jobs = append(jobs, func() audioRow {
					res, ch, err := subsync.AlignAudioChecks(v.speech, shiftFrom(v.ref, p.share, p.d), o)
					name := fmt.Sprintf("%s%+.0fs@%.0f%%", v.name, p.d, 100*p.share)
					return audioRow{name: name, kind: kind, res: res, ch: ch, err: err, errMs: math.NaN()}
				})
			}
		}
	}
	for _, a := range vids {
		for _, b := range vids {
			if a == b {
				continue
			}
			jobs = append(jobs, func() audioRow {
				res, ch, err := subsync.AlignAudioChecks(a.speech, b.sub, o)
				return audioRow{name: a.name + "←" + b.name, kind: "cross", res: res, ch: ch, err: err, errMs: math.NaN()}
			})
		}
	}
	rows := parallel(jobs)

	fmt.Fprintf(stdout, "%-40s %-7s %6s %6s %6s %6s %6s %6s %6s  %s\n", "name", "kind", "score", "worst", "peak", "agree", "part", "spread", "errMs", "status")
	for _, r := range rows {
		errMs := "-"
		if !math.IsNaN(r.errMs) {
			errMs = fmt.Sprintf("%.0f", r.errMs)
		}
		fmt.Fprintf(stdout, "%-40s %-7s %6.3f %6.3f %6.3f %6.3f %6.3f %6.3f %6s  %s\n", r.name, r.kind, r.res.Score, r.res.WorstWindow,
			r.ch.Peak, r.ch.Agreement, r.ch.Partial, r.ch.Spread, errMs, r.status())
	}
	return summary(stdout, rows)
}

// summary prints the ranges per measure and the verdict; 1 when a right pair
// is rejected or a cross or partial pair accepted.
func summary(w io.Writer, rows []audioRow) int {
	by := map[string][]audioRow{}
	count := map[string]int{} // right: rejected; cross, partial, small: accepted
	for _, r := range rows {
		by[r.kind] = append(by[r.kind], r)
		if (r.kind == "right") != (r.err == nil) { // small: accepted
			count[r.kind]++
		}
	}
	right, cross, partial := by["right"], by["cross"], by["partial"]
	fmt.Fprintf(w, "\n%d of %d right pairs rejected, %d of %d cross pairs accepted, %d of %d partial pairs accepted\n",
		count["right"], len(right), count["cross"], len(cross), count["partial"], len(partial))
	fmt.Fprintf(w, "%d of %d small partial pairs accepted (a wrong part of 10 or 20%%: not required)\n", count["small"], len(by["small"]))
	measures := []struct {
		name string
		f    func(audioRow) float64
	}{
		{"score", func(r audioRow) float64 { return r.res.Score }},
		{"worst", func(r audioRow) float64 { return r.res.WorstWindow }},
		{"peak", func(r audioRow) float64 { return r.ch.Peak }},
		{"agree", func(r audioRow) float64 { return r.ch.Agreement }},
	}
	for _, m := range measures {
		rv, cv, pv := values(right, m.f), values(cross, m.f), values(partial, m.f)
		fmt.Fprintf(w, "right min %s %.3f, median %.3f; cross max %s %.3f; partial max %s %.3f\n",
			m.name, at(rv, 0), median(rv), m.name, at(cv, len(cv)-1), m.name, at(pv, len(pv)-1))
	}
	// Measures with a maximum: the right pairs must stay below.
	for _, m := range []struct {
		name string
		f    func(audioRow) float64
	}{
		{"partial", func(r audioRow) float64 { return r.ch.Partial }},
		{"spread", func(r audioRow) float64 { return r.ch.Spread }},
	} {
		rv, cv, pv := values(right, m.f), values(cross, m.f), values(partial, m.f)
		fmt.Fprintf(w, "right max %s %.3f, median %.3f; cross min %s %.3f; partial min %s %.3f\n",
			m.name, at(rv, len(rv)-1), median(rv), m.name, at(cv, 0), m.name, at(pv, 0))
	}
	errs := values(right, func(r audioRow) float64 { return r.errMs })
	fmt.Fprintf(w, "offset error (right pairs): median %.0f ms, max %.0f ms\n", median(errs), at(errs, len(errs)-1))
	if count["right"]+count["cross"]+count["partial"] > 0 {
		return 1
	}
	return 0
}

// values are f of the measured rows, sorted, NaNs left out.
func values(rows []audioRow, f func(audioRow) float64) []float64 {
	var out []float64
	for _, r := range rows {
		if v := f(r); r.measured() && !math.IsNaN(v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

func at(xs []float64, i int) float64 {
	if i < 0 || i >= len(xs) {
		return math.NaN()
	}
	return xs[i]
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	if len(xs)%2 == 1 {
		return xs[len(xs)/2]
	}
	return (xs[len(xs)/2-1] + xs[len(xs)/2]) / 2
}

// parallel runs the jobs on all CPUs, results in job order.
func parallel(jobs []func() audioRow) []audioRow {
	rows := make([]audioRow, len(jobs))
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				rows[i] = jobs[i]()
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()
	return rows
}

// transform maps every cue time t to k·t + d.
func transform(cs []subsync.Cue, k, d float64) []subsync.Cue {
	out := make([]subsync.Cue, len(cs))
	for i, c := range cs {
		out[i] = subsync.Cue{Start: secs(c.Start.Seconds()*k + d), End: secs(c.End.Seconds()*k + d), Text: c.Text}
	}
	return out
}

func secs(s float64) time.Duration { return time.Duration(math.Round(s * float64(time.Second))) }

// place is where res puts subtitle time t (seconds).
func place(res subsync.Result, t float64) float64 {
	x := res.Ratio * t
	off := 0.0
	for _, s := range res.Segments {
		if s.From.Seconds() <= x {
			off = s.Offset.Seconds()
		}
	}
	return x + off
}

// offsetError is the median distance, in ms, between where got places the
// cue starts of sub (the subtitle transformed by k·t + d) and where truth
// places the same cues of the original.
func offsetError(truth, got subsync.Result, sub []subsync.Cue, k, d float64) float64 {
	var ds []float64
	for _, c := range sub {
		t := c.Start.Seconds()
		ds = append(ds, 1000*math.Abs(place(got, t)-place(truth, (t-d)/k)))
	}
	slices.Sort(ds)
	return median(ds)
}

// loadSpeech reads speech intervals in the format speech.Source caches:
// {"size","mtime","intervals":[[startMs,endMs],…]}.
func loadSpeech(path string) ([]subsync.Interval, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c struct {
		Intervals [][2]int64 `json:"intervals"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	out := make([]subsync.Interval, len(c.Intervals))
	for i, p := range c.Intervals {
		out[i] = subsync.Interval{Start: time.Duration(p[0]) * time.Millisecond, End: time.Duration(p[1]) * time.Millisecond}
	}
	return out, nil
}
