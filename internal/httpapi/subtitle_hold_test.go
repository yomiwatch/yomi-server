package httpapi

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// blockingSubtitles makes conversions run until they are cancelled, and
// counts the cancellations.
func blockingSubtitles(e *env) *atomic.Int32 {
	var cancelled atomic.Int32
	e.subHook = func(ctx context.Context, path string, index int, w io.Writer) error {
		<-ctx.Done()
		cancelled.Add(1)
		return ctx.Err()
	}
	e.api.subs.holdCheck = 10 * time.Millisecond
	return &cancelled
}

// A conversion goes on while its play session is alive, also with no
// request waiting, and stops once the session is gone.
func TestSubtitleConversionStopsWithItsSession(t *testing.T) {
	e := newEnv(t)
	cancelled := blockingSubtitles(e)
	_, sesTok, _ := e.tvSession()
	item, _ := e.movie("Alpha", probeH264, "")
	p := e.play(sesTok, item, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	e.do(e.h, "GET", p.subURL(2), nil, withContext(ctx)) // gives up
	eventually(t, "conversion started", func() bool { return e.subCalls() == 1 })
	time.Sleep(100 * time.Millisecond)
	if n := cancelled.Load(); n != 0 {
		t.Fatal("stopped while its session is alive")
	}
	e.player.Stop(p.SessionID)
	eventually(t, "conversion stopped", func() bool { return cancelled.Load() == 1 })
	// The next request starts it again.
	ctx2, cancel2 := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel2()
	e.do(e.h, "GET", p.subURL(2), nil, withContext(ctx2))
}

// Without a session (the subtitle worker's reference) a conversion stops
// once its last waiter leaves.
func TestSubtitleConversionStopsWithoutWaiters(t *testing.T) {
	e := newEnv(t)
	cancelled := blockingSubtitles(e)
	item, _ := e.movie("Alpha", probeH264, "")
	var fileID int64
	var path string
	if err := e.db.QueryRow(`SELECT id, path FROM files WHERE item_id = ?`, item).Scan(&fileID, &path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := e.api.SubtitleVTT(ctx, fileID, path, 2); err == nil {
		t.Fatal("no error after giving up")
	}
	eventually(t, "conversion stopped", func() bool { return cancelled.Load() == 1 })
}
