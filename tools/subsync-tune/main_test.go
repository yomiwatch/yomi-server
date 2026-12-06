package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

func writeSRT(t *testing.T, path string, shift time.Duration) {
	t.Helper()
	var cues []subsync.Cue
	at := 3 * time.Second
	for i := range 60 {
		d := time.Duration(1000+(i*737)%4000) * time.Millisecond
		cues = append(cues, subsync.Cue{Start: at + shift, End: at + d + shift, Text: fmt.Sprintf("Line %d", i)})
		at += d + time.Duration(200+(i*311)%2500)*time.Millisecond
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
	writeSRT(t, filepath.Join(dir, "film.ref.srt"), 0)
	writeSRT(t, filepath.Join(dir, "film.sub.srt"), -2*time.Second)
	writeSRT(t, filepath.Join(dir, "lonely.ref.srt"), 0)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-out", out, dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "film") || !strings.Contains(stdout.String(), "+2.000s") || strings.Contains(stdout.String(), "lonely") {
		t.Errorf("output:\n%s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(out, "film.synced.srt")); err != nil {
		t.Error(err)
	}
}

func TestRunUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 {
		t.Errorf("exit %d", code)
	}
}
