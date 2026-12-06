package main

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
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
