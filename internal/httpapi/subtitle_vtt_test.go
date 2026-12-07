package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubtitleVTTUsesTheCache(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 2; i++ {
		b, err := e.api.SubtitleVTT(context.Background(), 7, "/media/a.mkv", 3)
		if err != nil || !strings.Contains(string(b), "Hello") {
			t.Fatalf("got %q %v", b, err)
		}
	}
	e.subMu.Lock()
	n := len(e.subs)
	e.subMu.Unlock()
	if n != 1 {
		t.Errorf("converted %d times, want 1 (cached)", n)
	}
	if _, err := e.api.SubtitleVTT(context.Background(), 7, "/media/a.mkv", 1001); err == nil {
		t.Error("an external index must be refused")
	}
}

// A video replaced at the same path (same file id) is extracted again: the
// cache key includes the video's size and mtime.
func TestSubtitleVTTReextractsAReplacedVideo(t *testing.T) {
	e := newEnv(t)
	video := filepath.Join(t.TempDir(), "a.mkv")
	if err := os.WriteFile(video, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	get := func() {
		t.Helper()
		if _, err := e.api.SubtitleVTT(context.Background(), 7, video, 3); err != nil {
			t.Fatal(err)
		}
	}
	get()
	get()
	if err := os.WriteFile(video, []byte("a new encode"), 0o644); err != nil {
		t.Fatal(err)
	}
	get()
	e.subMu.Lock()
	n := len(e.subs)
	e.subMu.Unlock()
	if n != 2 {
		t.Errorf("converted %d times, want 2", n)
	}
}
