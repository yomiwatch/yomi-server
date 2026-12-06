package httpapi

import (
	"context"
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
