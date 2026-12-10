package subs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileRefusesHugeFiles(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.srt")
	if err := os.WriteFile(ok, make([]byte, MaxFileSize), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(ok); err != nil || len(b) != MaxFileSize {
		t.Fatalf("a file of MaxFileSize: %d bytes, %v", len(b), err)
	}
	big := filepath.Join(dir, "big.srt")
	if err := os.WriteFile(big, make([]byte, MaxFileSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(big); err == nil {
		t.Fatal("a file over MaxFileSize was read")
	}
}

func TestFFmpegFormatCoversEverySidecarExt(t *testing.T) {
	for ext := range sidecarExts {
		if FFmpegFormat(ext) == "" {
			t.Errorf("no ffmpeg format for %s", ext)
		}
	}
	if FFmpegFormat(".mkv") != "" {
		t.Error(".mkv got a subtitle format")
	}
}
