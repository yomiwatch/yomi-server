// Command subsync-tune runs the subtitle sync over a local folder of pairs,
// to tune the subsync options on real material (which stays out of the repo):
//
//	go run ./tools/subsync-tune [-min-score S] [-min-window W] [-max-segments N] [-split-penalty P] [-cross] [-out DIR] FOLDER
//	go run ./tools/subsync-tune -audio [-min-score S] [-min-window W] [-min-peak P] [-min-agree A] [-max-partial X] [-max-spread S] FOLDER
//
// FOLDER holds pairs <name>.ref.<ext> (the reference, e.g. the embedded
// English subtitle) and <name>.sub.<ext> (the subtitle to sync), ext one of
// srt, vtt, ass, ssa. Per pair it prints the correction, score, worst window
// and time. An optional <name>.want holds the known correction as
// "<ratio> <offset s> [<offset s> …]" (one offset per segment); the result
// is then marked as matching it or not.
//
// -cross also aligns every reference with every other pair's subtitle: these
// must all be rejected, so it shows how close wrong subtitles get.
// With -out it writes each accepted corrected subtitle as DIR/<name>.synced.srt.
//
// -audio tunes AlignAudio instead, on the pairs that also have
// <name>.speech.json (the video's speech in the format speech.Source caches:
// {"size","mtime","intervals":[[startMs,endMs],…]}), so the tool never needs
// the video. Ground truth is Align(reference, subtitle). Right pairs are the
// subtitle and its variants (+3.7 s, −8 s, times ×25/23.976 and
// ×23.976/25) against the video's speech, with the median offset error
// against the ground truth; cross pairs are every video's speech against
// every other video's subtitle, and partial pairs each video's reference
// shifted by ±6 s from 30, 50 and 70% of its cues on (both must all be
// rejected). It prints score, worst window, peak, agreement, partial and
// spread per pair and the ranges per measure.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

var exts = []string{"srt", "vtt", "ass", "ssa"}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("subsync-tune", flag.ContinueOnError)
	fs.SetOutput(stderr)
	d := subsync.DefaultOptions()
	minScore := fs.Float64("min-score", d.MinScore, "accept at or above this score")
	minWindow := fs.Float64("min-window", d.MinWindowScore, "and with the worst window at or above this")
	maxSeg := fs.Int("max-segments", d.MaxSegments, "at most this many segments")
	split := fs.Float64("split-penalty", d.SplitPenalty, "cost of a jump")
	cross := fs.Bool("cross", false, "also align each reference with the other pairs' subtitles (all must be rejected)")
	out := fs.String("out", "", "write corrected subtitles to this folder")
	audio := fs.Bool("audio", false, "align the subtitles against <name>.speech.json instead (-min-score and -min-window then default to the audio ones)")
	da := subsync.DefaultAudioOptions()
	minPeak := fs.Float64("min-peak", da.MinPeak, "-audio: accept with the peak at or above this")
	minAgree := fs.Float64("min-agree", da.MinAgreement, "-audio: and the window agreement at or above this")
	maxPartial := fs.Float64("max-partial", da.MaxPartial, "-audio: and no head or tail of the subtitle gaining more than this Score (times its share of the cue time) at another offset 1–30 s away")
	maxSpread := fs.Float64("max-spread", da.MaxSpread, "-audio: and the agreeing windows' offsets with an IQR of at most this (s)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: subsync-tune [flags] FOLDER")
		return 2
	}
	if *audio {
		ao := subsync.AudioOptions{MinScore: da.MinScore, MinWindowScore: da.MinWindowScore, MinPeak: *minPeak, MinAgreement: *minAgree,
			MaxPartial: *maxPartial, MaxSpread: *maxSpread}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "min-score":
				ao.MinScore = *minScore
			case "min-window":
				ao.MinWindowScore = *minWindow
			}
		})
		return runAudio(fs.Arg(0), ao, stdout, stderr)
	}
	o := subsync.Options{MinScore: *minScore, MinWindowScore: *minWindow, MaxSegments: *maxSeg, SplitPenalty: *split}
	pairs, err := findPairs(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "subsync-tune:", err)
		return 1
	}
	if len(pairs) == 0 {
		fmt.Fprintln(stderr, "subsync-tune: no <name>.ref.<ext> + <name>.sub.<ext> pairs found")
		return 1
	}
	refs, subs := map[string][]subsync.Cue{}, map[string][]subsync.Cue{}
	failed := 0
	for _, p := range pairs {
		ref, err1 := load(p.ref)
		sub, err2 := load(p.sub)
		if err := errors.Join(err1, err2); err != nil {
			fmt.Fprintf(stdout, "%-30s error: %v\n", p.name, err)
			failed++
			continue
		}
		refs[p.name], subs[p.name] = ref, sub
	}
	fmt.Fprintf(stdout, "%-30s %5s %5s %9s %6s %6s %4s %6s  %s\n", "name", "ref", "sub", "ratio", "score", "worst", "drop", "ms", "segments / result")
	mismatched := 0
	for _, p := range pairs {
		ref, sub := refs[p.name], subs[p.name]
		if ref == nil {
			continue
		}
		res, err := line(stdout, p.name, ref, sub, o)
		if err != nil && !errors.Is(err, subsync.ErrNoMatch) && !isSparse(err) {
			failed++
		}
		if w, ok, werr := readWant(filepath.Join(fs.Arg(0), p.name+".want")); werr != nil {
			fmt.Fprintf(stdout, "%-30s want: %v\n", "", werr)
		} else if ok {
			verdict := "matches .want"
			if err != nil || !w.matches(res) {
				verdict = "DIFFERS from .want " + w.String()
				mismatched++
			}
			fmt.Fprintf(stdout, "%-30s %s\n", "", verdict)
		}
		if *out != "" && err == nil {
			if err := write(filepath.Join(*out, p.name+".synced.srt"), res.Cues); err != nil {
				fmt.Fprintln(stderr, "subsync-tune:", err)
				return 1
			}
		}
	}
	if *cross {
		fmt.Fprintln(stdout, "\ncross pairs (reference ← other subtitle), all should be rejected:")
		accepted, total := 0, 0
		for _, a := range pairs {
			for _, b := range pairs {
				if a.name == b.name || refs[a.name] == nil || subs[b.name] == nil {
					continue
				}
				total++
				if _, err := line(stdout, a.name+" ← "+b.name, refs[a.name], subs[b.name], o); err == nil {
					accepted++
				}
			}
		}
		fmt.Fprintf(stdout, "%d of %d cross pairs accepted\n", accepted, total)
		if accepted > 0 {
			failed++
		}
	}
	if failed > 0 || mismatched > 0 {
		return 1
	}
	return 0
}

func isSparse(err error) bool {
	return errors.Is(err, subsync.ErrReferenceTooSparse) || errors.Is(err, subsync.ErrSubtitleTooSparse)
}

// line aligns one pair and prints its row.
func line(w io.Writer, name string, ref, sub []subsync.Cue, o subsync.Options) (subsync.Result, error) {
	t0 := time.Now()
	res, err := subsync.Align(ref, sub, o)
	took := time.Since(t0)
	status := "ok"
	switch {
	case errors.Is(err, subsync.ErrNoMatch):
		status = "REJECTED"
	case err != nil:
		status = err.Error()
	case res.IsIdentity(50 * time.Millisecond):
		status = "ok (already in sync)"
	}
	var segs []string
	for _, s := range res.Segments {
		segs = append(segs, fmt.Sprintf("%s:%+.3fs", s.From.Truncate(time.Second), s.Offset.Seconds()))
	}
	fmt.Fprintf(w, "%-30s %5d %5d %9.6f %6.3f %6.3f %4d %6d  %s %s\n", name, len(ref), len(sub),
		res.Ratio, res.Score, res.WorstWindow, res.Dropped, took.Milliseconds(), strings.Join(segs, " "), status)
	return res, err
}

type want struct {
	ratio   float64
	offsets []float64
}

func (w want) String() string {
	return fmt.Sprintf("(ratio %.6f, offsets %v)", w.ratio, w.offsets)
}

// matches: same ratio (1e-4), same number of segments, offsets within 100 ms.
func (w want) matches(r subsync.Result) bool {
	if math.Abs(r.Ratio-w.ratio) > 1e-4 || len(r.Segments) != len(w.offsets) {
		return false
	}
	for i, s := range r.Segments {
		if math.Abs(s.Offset.Seconds()-w.offsets[i]) > 0.1 {
			return false
		}
	}
	return true
}

// readWant reads <name>.want; ok is false when there is none.
func readWant(path string) (want, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return want{}, false, nil
	}
	if err != nil {
		return want{}, false, err
	}
	f := strings.Fields(string(data))
	if len(f) < 2 {
		return want{}, false, fmt.Errorf("%s: want \"<ratio> <offset> […]\"", path)
	}
	var nums []float64
	for _, x := range f {
		v, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return want{}, false, fmt.Errorf("%s: %v", path, err)
		}
		nums = append(nums, v)
	}
	return want{nums[0], nums[1:]}, true, nil
}

type pair struct{ name, ref, sub string }

func findPairs(dir string) ([]pair, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{} // "<name>.ref" / "<name>.sub" → path
	for _, e := range entries {
		ext := strings.TrimPrefix(filepath.Ext(e.Name()), ".")
		if e.IsDir() || !contains(exts, strings.ToLower(ext)) {
			continue
		}
		key := strings.TrimSuffix(e.Name(), "."+ext)
		if prev, ok := files[key]; ok {
			return nil, fmt.Errorf("both %s and %s: keep one", filepath.Base(prev), e.Name())
		}
		files[key] = filepath.Join(dir, e.Name())
	}
	var pairs []pair
	for key, refPath := range files {
		name, ok := strings.CutSuffix(key, ".ref")
		if !ok {
			continue
		}
		if subPath, ok := files[name+".sub"]; ok {
			pairs = append(pairs, pair{name, refPath, subPath})
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].name < pairs[j].name })
	return pairs, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func load(path string) ([]subsync.Cue, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return subsync.Parse(f, strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."))
}

func write(path string, cues []subsync.Cue) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := subsync.WriteSRT(f, cues); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
