package fingerprint

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAvailableParsesMuxers(t *testing.T) {
	with := script(t, "printf 'Muxers:\\n E  chromaprint     Chromaprint\\n E  mp4 MP4\\n'\n")
	without := script(t, "printf 'Muxers:\\n E  mp4 MP4\\n E  null  raw null video\\n'\n")
	if !Available(context.Background(), with) {
		t.Error("with chromaprint: want true")
	}
	if Available(context.Background(), without) {
		t.Error("without chromaprint: want false")
	}
	if Available(context.Background(), filepath.Join(t.TempDir(), "missing")) {
		t.Error("missing ffmpeg: want false")
	}
}

func audioInfo() probe.Info {
	return probe.Info{Audio: []probe.Audio{{Index: 1, Channels: 2, Default: true}}}
}

func TestPrintCaches(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	ff := script(t, "echo x >> "+count+"\nprintf '\\001\\000\\000\\000\\002\\000\\000\\000'\n")
	file := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(file, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Source{FFmpeg: ff, CacheDir: func(id int64) string { return filepath.Join(dir, "cache") }}
	runs := func() int {
		b, _ := os.ReadFile(count)
		return len(b) / 2
	}
	for i, want := range []int{1, 1} {
		v, err := s.Print(context.Background(), 1, file, audioInfo())
		if err != nil || !slices.Equal(v, []uint32{1, 2}) {
			t.Fatalf("print %d: %v %v", i, v, err)
		}
		if runs() != want {
			t.Fatalf("print %d: %d runs, want %d", i, runs(), want)
		}
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Print(context.Background(), 1, file, audioInfo()); err != nil || runs() != 2 {
		t.Fatalf("after mtime change: %d runs, err %v", runs(), err)
	}
}

func TestPrintNoAudio(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	ff := script(t, "echo x >> "+count+"\n")
	v, err := Source{FFmpeg: ff}.Print(context.Background(), 1, filepath.Join(dir, "v.mkv"), probe.Info{})
	if v != nil || err != nil {
		t.Fatalf("got %v, %v", v, err)
	}
	if _, err := os.Stat(count); err == nil {
		t.Error("ffmpeg ran")
	}
}

func TestPrintRealFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil || !Available(context.Background(), ffmpeg) {
		t.Skip("no ffmpeg with chromaprint")
	}
	file := filepath.Join(t.TempDir(), "x.m4a")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=f=440:d=60", "-c:a", "aac", file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	info := probe.Info{Audio: []probe.Audio{{Index: 0, Channels: 1, Default: true}}}
	v, err := Source{FFmpeg: ffmpeg}.Print(context.Background(), 1, file, info)
	if err != nil {
		t.Fatal(err)
	}
	if want := 60 / Step; math.Abs(float64(len(v))-want) > 25 {
		t.Errorf("%d values, want about %.0f", len(v), want)
	}
}
