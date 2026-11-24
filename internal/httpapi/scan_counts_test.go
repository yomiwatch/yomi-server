package httpapi

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

// TestStatusCountsAfterRealScan runs the first start as the admin UI does
// it, with a real scan (ffprobe) of one tiny file made by ffmpeg, on the
// production database handles (one writer, read-only pool): GET /status
// before the scan, the scan through the API, GET /status polls until it is
// done, and then the next GET /status counts the new movie, without
// waiting for the counts cache to expire (the clock stands still here).
func TestStatusCountsAfterRealScan(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s in the PATH", tool)
		}
	}
	e := newEnv(t, func(c *Config) {
		c.Scanner = scan.New(c.DB, func(ctx context.Context, path string) (probe.Info, []byte, error) {
			return probe.Run(ctx, "ffprobe", path)
		}, c.Now)
		c.Matcher = nil
	})
	dir := filepath.Join(e.media, "movies")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=160x120:r=10:d=1",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo",
		"-t", "1", "-shortest", filepath.Join(dir, "Tiny (2020).mkv")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}

	if n := e.status().Counts.Movies; n != 0 {
		t.Fatalf("movies before the scan = %d", n)
	}
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)

	deadline := time.Now().Add(20 * time.Second)
	for {
		s := e.status()
		if len(s.Scans) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the scan did not finish within 20 s: %+v", s.Scans)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := e.status().Counts.Movies; n != 1 {
		t.Fatalf("movies right after the scan = %d, want 1", n)
	}
}

// TestRefreshedInvalidateWaitsForNewerFetch: after invalidate, get with
// waitFirst neither answers with the old value nor follows a fetch that
// started before the change; it waits for a fetch of its own. When the
// older fetch ends last, its value does not replace the newer one.
func TestRefreshedInvalidateWaitsForNewerFetch(t *testing.T) {
	e := newEnv(t)
	var r refreshed[int]
	ctx := context.Background()
	fetchOf := func(v int) func(context.Context) (int, error) {
		return func(context.Context) (int, error) { return v, nil }
	}
	if v, _, _ := get(e.api, &r, ctx, time.Hour, true, fetchOf(1)); v != 1 {
		t.Fatalf("first value %d", v)
	}
	if v, _, _ := get(e.api, &r, ctx, time.Hour, true, fetchOf(9)); v != 1 {
		t.Fatalf("cached value %d, want 1 (within the TTL)", v)
	}

	// A fetch from before the change still runs when the change comes.
	oldStarted, oldRelease := make(chan struct{}), make(chan struct{})
	r.invalidate()
	oldDone := make(chan int, 1)
	go func() {
		v, _, _ := get(e.api, &r, ctx, time.Hour, true, func(context.Context) (int, error) {
			close(oldStarted)
			<-oldRelease
			return 2, nil
		})
		oldDone <- v
	}()
	<-oldStarted
	r.invalidate()

	newDone := make(chan int, 1)
	go func() {
		v, _, _ := get(e.api, &r, ctx, time.Hour, true, fetchOf(3))
		newDone <- v
	}()
	select {
	case v := <-newDone:
		if v != 3 {
			t.Fatalf("after the change: %d, want 3 (fetched after it)", v)
		}
	case <-time.After(3 * time.Second):
		close(oldRelease)
		t.Fatal("get after invalidate waited for the fetch from before it")
	}
	close(oldRelease)
	<-oldDone
	if v, _, _ := get(e.api, &r, ctx, time.Hour, true, fetchOf(9)); v != 3 {
		t.Fatalf("after the older fetch ended: %d, want 3", v)
	}
}
