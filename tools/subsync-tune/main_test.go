package main

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

// writeSRT writes 200 cues with random timing from seed, shifted by shift.
func writeSRT(t *testing.T, path string, seed uint64, shift time.Duration) {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 1))
	var cues []subsync.Cue
	at := 3 * time.Second
	for i := range 200 {
		d := time.Duration(1000+r.IntN(4000)) * time.Millisecond
		cues = append(cues, subsync.Cue{Start: at + shift, End: at + d + shift, Text: fmt.Sprintf("Line %d", i)})
		at += d + time.Duration(200+r.IntN(2500))*time.Millisecond
		if r.IntN(20) == 0 {
			at += time.Duration(5+r.IntN(30)) * time.Second
		}
	}
	var buf bytes.Buffer
	if err := subsync.WriteSRT(&buf, cues); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	writeSRT(t, filepath.Join(dir, "film.ref.srt"), 1, 0)
	writeSRT(t, filepath.Join(dir, "film.sub.srt"), 1, -2*time.Second)
	os.WriteFile(filepath.Join(dir, "film.want"), []byte("1 2.0\n"), 0o644)
	writeSRT(t, filepath.Join(dir, "other.ref.srt"), 2, 0)
	writeSRT(t, filepath.Join(dir, "other.sub.srt"), 2, time.Second)
	writeSRT(t, filepath.Join(dir, "lonely.ref.srt"), 3, 0)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-cross", "-out", out, dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	o := stdout.String()
	for _, s := range []string{"+2.000s", "-1.000s", "matches .want", "0 of 2 cross pairs accepted"} {
		if !strings.Contains(o, s) {
			t.Errorf("output lacks %q:\n%s", s, o)
		}
	}
	if strings.Contains(o, "lonely") {
		t.Errorf("unpaired file listed:\n%s", o)
	}
	if _, err := os.Stat(filepath.Join(out, "film.synced.srt")); err != nil {
		t.Error(err)
	}
}

func TestRunWantDiffers(t *testing.T) {
	dir := t.TempDir()
	writeSRT(t, filepath.Join(dir, "film.ref.srt"), 1, 0)
	writeSRT(t, filepath.Join(dir, "film.sub.srt"), 1, -2*time.Second)
	os.WriteFile(filepath.Join(dir, "film.want"), []byte("1 3.5\n"), 0o644)
	var stdout, stderr bytes.Buffer
	if code := run([]string{dir}, &stdout, &stderr); code != 1 || !strings.Contains(stdout.String(), "DIFFERS") {
		t.Errorf("exit %d:\n%s", code, stdout.String())
	}
}

func TestRunCollision(t *testing.T) {
	dir := t.TempDir()
	writeSRT(t, filepath.Join(dir, "film.ref.srt"), 1, 0)
	writeSRT(t, filepath.Join(dir, "film.ref.vtt"), 1, 0)
	var stdout, stderr bytes.Buffer
	if code := run([]string{dir}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "keep one") {
		t.Errorf("exit %d: %s", code, stderr.String())
	}
}

func TestRunUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 {
		t.Errorf("exit %d", code)
	}
}

// writeSpeech writes the cue times of an SRT as <name>.speech.json, the
// format speech.Source caches, as if a perfect detector heard them.
func writeSpeech(t *testing.T, srt, path string) {
	t.Helper()
	cues, err := load(srt)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(`{"size":1,"mtime":2,"intervals":[`)
	for i, c := range cues {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "[%d,%d]", c.Start.Milliseconds(), c.End.Milliseconds())
	}
	b.WriteString("]}")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTuneAudioMode(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []struct {
		name  string
		seed  uint64
		shift time.Duration
	}{{"film", 1, -2 * time.Second}, {"other", 2, time.Second}} {
		ref := filepath.Join(dir, v.name+".ref.srt")
		writeSRT(t, ref, v.seed, 0)
		writeSRT(t, filepath.Join(dir, v.name+".sub.srt"), v.seed, v.shift)
		writeSpeech(t, ref, filepath.Join(dir, v.name+".speech.json"))
	}
	writeSRT(t, filepath.Join(dir, "nospeech.ref.srt"), 3, 0)
	writeSRT(t, filepath.Join(dir, "nospeech.sub.srt"), 3, 0)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-audio", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	o := stdout.String()
	rows := map[string][]string{} // "<name> <kind>" → fields after it
	for _, l := range strings.Split(o, "\n") {
		f := strings.Fields(l)
		if len(f) >= 10 && (f[1] == "right" || f[1] == "cross" || f[1] == "partial" || f[1] == "small") {
			rows[f[0]+" "+f[1]] = f[2:]
		}
	}
	// The embedded track as it is counts as a right pair too ("<name>.ref").
	for _, name := range []string{"film", "film+3.7s", "film-8s", "film@25/23.976", "film@23.976/25", "other", "film.ref", "other.ref"} {
		r, ok := rows[name+" right"]
		if !ok {
			t.Errorf("no right row for %s:\n%s", name, o)
			continue
		}
		// score worst peak agree partial spread offsetErrMs status
		if r[7] != "ok" {
			t.Errorf("%s rejected: %v", name, r)
		}
		if ms, err := strconv.Atoi(r[6]); err != nil || ms > 100 {
			t.Errorf("%s offset error %q ms", name, r[6])
		}
	}
	for _, name := range []string{"film←other", "other←film"} {
		r, ok := rows[name+" cross"]
		if !ok || r[7] != "REJECTED" {
			t.Errorf("cross %s: %v\n%s", name, r, o)
		}
	}
	// The reference shifted by ±6 s from 30, 50 and 70% of its cues on.
	for _, name := range []string{"film+6s@30%", "film-6s@30%", "film+6s@50%", "film-6s@50%", "film+6s@70%", "other-6s@70%"} {
		if r, ok := rows[name+" partial"]; !ok || r[7] != "REJECTED" {
			t.Errorf("partial %s: %v\n%s", name, r, o)
		}
	}
	// Wrong parts of 10 and 20% are only reported.
	if _, ok := rows["film+6s@90% small"]; !ok {
		t.Errorf("no small partial row:\n%s", o)
	}
	if strings.Contains(o, "nospeech") {
		t.Errorf("video without speech listed:\n%s", o)
	}
	for _, s := range []string{"right min score", "cross max score", "0 of 2 cross pairs accepted", "0 of 12 partial pairs accepted", "0 of 12 right pairs rejected", "of 16 small partial pairs accepted", "right max partial", "right max spread"} {
		if !strings.Contains(o, s) {
			t.Errorf("output lacks %q:\n%s", s, o)
		}
	}
}

// A variant whose ratio, combined with the truth's, is not one AlignAudio
// tries is no right pair.
func TestReachable(t *testing.T) {
	for _, c := range []struct {
		r    float64
		want bool
	}{{1, true}, {25 / ntsc, true}, {ntsc / 25, true}, {(ntsc / 25) / (25 / ntsc), false}} {
		if got := reachable(c.r); got != c.want {
			t.Errorf("reachable(%v) = %v", c.r, got)
		}
	}
}
