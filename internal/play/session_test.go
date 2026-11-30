package play

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/hw"
)

// TestMain lets the test binary also act as a fake ffmpeg: with
// YOMI_FAKE_FFMPEG=1 it writes index.m3u8 in the output folder (last
// argument) and then sleeps for a long time, so session tests do not
// depend on ffmpeg.
func TestMain(m *testing.M) {
	switch os.Getenv("YOMI_FAKE_FFMPEG") {
	case "1", "exit":
		if len(os.Args) > 1 {
			playlist := "#EXTM3U\n#EXT-X-ENDLIST\n"
			if v, ok := os.LookupEnv("YOMI_FAKE_PLAYLIST"); ok {
				playlist = v
			}
			_ = os.WriteFile(os.Args[len(os.Args)-1], []byte(playlist), 0o644)
		}
		if os.Getenv("YOMI_FAKE_FFMPEG") == "1" {
			time.Sleep(time.Hour)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func fakeManager(t *testing.T, clock *fakeClock) *Manager {
	t.Setenv("YOMI_FAKE_FFMPEG", "1")
	cfg := ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0], MaxTranscodes: 2}
	if clock != nil {
		cfg.Now = clock.Now
	}
	return mustManager(t, cfg)
}

func mustManager(t *testing.T, cfg ManagerConfig) *Manager {
	t.Helper()
	if cfg.FreeSpace == nil { // tests do not depend on the free space on this machine
		cfg.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	}
	m, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

var (
	videoDecision = Decision{Method: "video", VideoCodec: "h264", AudioIndex: -1, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920}
	remuxDecision = Decision{Method: "remux", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 320}
)

func TestReapStopsIdleSession(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	m := fakeManager(t, clock)
	s, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}

	clock.Add(30 * time.Second)
	m.Reap()
	if _, ok := m.Get(s.ID); !ok {
		t.Fatal("session already reaped after 30 s")
	}
	// Get touched the session; 61 s later it is idle.
	clock.Add(61 * time.Second)
	m.Reap()
	if _, ok := m.Get(s.ID); ok {
		t.Fatal("session not reaped")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("process still running")
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("folder still exists: %v", err)
	}
	m.Stop(s.ID) // idempotent
}

func TestBusy(t *testing.T) {
	m := fakeManager(t, nil)
	for range 2 {
		if _, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	// Remux does not count.
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if s.IsVideo {
		t.Fatal("remux counts as video")
	}
}

func TestStartupClearsDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "old", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stray.m4s"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustManager(t, ManagerConfig{Dir: dir})
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != markerFile {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}

	// Empty folder: the marker is written.
	empty := t.TempDir()
	mustManager(t, ManagerConfig{Dir: empty})
	if _, err := os.Stat(filepath.Join(empty, markerFile)); err != nil {
		t.Fatalf("marker not written: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "new")
	mustManager(t, ManagerConfig{Dir: missing})
	if _, err := os.Stat(filepath.Join(missing, markerFile)); err != nil {
		t.Fatalf("folder/marker not created: %v", err)
	}
}

func TestNewManagerRejectsUnsafeDir(t *testing.T) {
	foreign := t.TempDir()
	keep := filepath.Join(foreign, "important.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", "/", "//", "relative/path", foreign} {
		if m, err := NewManager(ManagerConfig{Dir: dir}); err == nil {
			m.Close()
			t.Errorf("Dir %q accepted", dir)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("file removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(foreign, markerFile)); !os.IsNotExist(err) {
		t.Fatal("marker written in a foreign folder")
	}
}

func TestStartAfterClose(t *testing.T) {
	m := fakeManager(t, nil)
	m.Close()
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
}

func TestExitedVideoFreesSlot(t *testing.T) {
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: "true", MaxTranscodes: 2})
	for range 2 {
		s, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
		if err != nil {
			t.Fatal(err)
		}
		<-s.done
	}
	if _, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
}

func TestSessionPath(t *testing.T) {
	s := &Session{Dir: "/t/abc"}
	for _, name := range []string{"index.m3u8", "init.mp4", "seg0.m4s", "seg123.m4s"} {
		if p, ok := s.Path(name); !ok || p != filepath.Join("/t/abc", name) {
			t.Errorf("Path(%q) = %q, %v", name, p, ok)
		}
	}
	for _, name := range []string{"../x", "foo.txt", "seg.m4s", "seg1.m4s/../../x", "segx.m4s", ""} {
		if _, ok := s.Path(name); ok {
			t.Errorf("Path(%q) allowed", name)
		}
	}
}

const oneSegment = "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10.417,\nseg0.m4s\n"

// startWithPlaylist starts a fake session whose ffmpeg writes playlist and
// keeps running, and returns the session and the playlist's path.
func startWithPlaylist(t *testing.T, playlist string) (*Session, string) {
	t.Helper()
	m := fakeManager(t, nil)
	t.Setenv("YOMI_FAKE_PLAYLIST", playlist)
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(s.Dir, "index.m3u8")
}

// hls.js reloads a live playlist after its last segment's duration; with
// only one segment that is when the buffer runs out, so playback stalls
// (a remux of a source with 10 s between keyframes). WaitReady waits for a
// second segment.
func TestWaitReadyWaitsForASecondSegment(t *testing.T) {
	defer setSecondSegmentWait(t, 10*time.Second)()
	s, path := startWithPlaylist(t, oneSegment)
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = os.WriteFile(path, []byte(oneSegment+"#EXTINF:10.417,\nseg1.m4s\n"), 0o644)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 5*time.Second {
		t.Fatalf("WaitReady returned after %v, want right after the second segment (~400 ms)", d)
	}
}

// A slow transcode does not hold the start for long: after
// secondSegmentWait the first segment is enough.
func TestWaitReadyStopsWaitingForASecondSegment(t *testing.T) {
	defer setSecondSegmentWait(t, 300*time.Millisecond)()
	s, _ := startWithPlaylist(t, oneSegment)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 5*time.Second {
		t.Fatalf("WaitReady returned after %v, want after secondSegmentWait (300 ms)", d)
	}
}

// A finished playlist (ENDLIST) is ready, also with one segment.
func TestWaitReadyFinishedPlaylistWithOneSegment(t *testing.T) {
	defer setSecondSegmentWait(t, 10*time.Second)()
	s, _ := startWithPlaylist(t, oneSegment+"#EXT-X-ENDLIST\n")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("WaitReady waited %v for a finished playlist", d)
	}
}

func setSecondSegmentWait(t *testing.T, d time.Duration) func() {
	t.Helper()
	old := secondSegmentWait
	secondSegmentWait = d
	return func() { secondSegmentWait = old }
}

func TestWaitReadyReportsFailure(t *testing.T) {
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: "sh"})
	// BuildArgs starts with -nostdin; sh fails on it with a message on stderr.
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err == nil {
		t.Fatal("no error")
	}
	if s.Err() == nil {
		t.Fatal("Err() empty after failure")
	}
}

func TestIntegrationRemux(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	src := filepath.Join(t.TempDir(), "test.mkv")
	gen := exec.Command(ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=8",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=8",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("create test file: %v\n%s", err, out)
	}

	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: ffmpeg})
	s, err := m.Start(context.Background(), src, remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(s.Dir, "seg0.m4s")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("seg0.m4s not within 10 s")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "init.mp4")); err != nil {
		t.Fatal(err)
	}
}

// A limited session on the CPU really comes out in the step's box: 1080p in,
// 720p out.
func TestIntegrationLimitedTranscode(t *testing.T) {
	ffmpeg, ffprobe := ffTools(t)
	src := filepath.Join(t.TempDir(), "test.mkv")
	gen := exec.Command(ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24", "-t", "6",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "24", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("create test file: %v\n%s", err, out)
	}

	d := Decision{Method: "video", VideoCodec: "h264", VideoKbps: 4000, BoxWidth: 1280, BoxHeight: 720, OutHeight: 720,
		AudioIndex: -1, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 1920, SourceHeight: 1080}
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: ffmpeg})
	s, err := m.Start(context.Background(), src, d, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(s.Dir, "seg0.m4s")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("seg0.m4s not within 30 s")
		case <-time.After(100 * time.Millisecond):
		}
	}
	initSeg, err := os.ReadFile(filepath.Join(s.Dir, "init.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	seg0, err := os.ReadFile(filepath.Join(s.Dir, "seg0.m4s"))
	if err != nil {
		t.Fatal(err)
	}
	joined := filepath.Join(t.TempDir(), "seg0.mp4")
	if err := os.WriteFile(joined, append(initSeg, seg0...), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "csv=p=0", joined).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "1280,720" {
		t.Errorf("width,height = %q, want 1280,720", got)
	}
}

// has checks whether a session still exists without marking it as used.
func has(m *Manager, id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[id]
	return ok
}

// A finished remux (ENDLIST) gets no more requests while the player is
// paused; such a session stays for 30 minutes, a running one only 60 s.
func TestFinishedSessionLongerIdleTimeout(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	t.Setenv("YOMI_FAKE_FFMPEG", "exit")
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0], Now: clock.Now})
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.done
	if s.Err() != nil {
		t.Fatalf("fake ffmpeg failed: %v", s.Err())
	}
	clock.Add(61 * time.Second)
	m.Reap()
	if !has(m, s.ID) {
		t.Fatal("finished session reaped after 61 s")
	}
	clock.Add(28 * time.Minute)
	m.Reap()
	if !has(m, s.ID) {
		t.Fatal("finished session reaped after 29 min")
	}
	clock.Add(time.Minute)
	m.Reap()
	if has(m, s.ID) {
		t.Fatal("finished session not reaped after 30 min")
	}
}

// A failed ffmpeg keeps the short timeout.
func TestFailedSessionShortIdleTimeout(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: "false", Now: clock.Now})
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.done
	clock.Add(61 * time.Second)
	m.Reap()
	if has(m, s.ID) {
		t.Fatal("failed session not reaped after 61 s")
	}
}

func TestStartRefusesWhenTranscodeDirFull(t *testing.T) {
	var free uint64 = 1 << 30 // 1 GiB
	var freeErr error
	t.Setenv("YOMI_FAKE_FFMPEG", "1")
	dir := t.TempDir()
	var asked string
	m := mustManager(t, ManagerConfig{Dir: dir, FFmpeg: os.Args[0],
		FreeSpace: func(d string) (uint64, error) { asked = d; return free, freeErr }})
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("err = %v, want ErrNoSpace", err)
	}
	if asked != dir {
		t.Fatalf("free space asked for %q, want %q", asked, dir)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 { // only the marker
		t.Fatalf("session folder created: %v", entries)
	}
	free = 3 << 30
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("with 3 GiB free: %v", err)
	}
	// If the space cannot be determined, do not block.
	free, freeErr = 0, errors.New("statfs failed")
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("on a FreeSpace error: %v", err)
	}
}

func TestFreeSpaceOK(t *testing.T) {
	var free uint64 = 1 << 30
	var freeErr error
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0],
		FreeSpace: func(string) (uint64, error) { return free, freeErr }})
	if m.FreeSpaceOK() {
		t.Fatal("1 GiB free: want not OK")
	}
	free = DefaultMinFree
	if !m.FreeSpaceOK() {
		t.Fatal("exactly the minimum: want OK")
	}
	free, freeErr = 0, errors.New("statfs failed")
	if !m.FreeSpaceOK() {
		t.Fatal("unknown free space: want OK")
	}
}

func TestDefaultFreeSpace(t *testing.T) {
	n, err := freeSpace(t.TempDir())
	if err != nil || n == 0 {
		t.Fatalf("freeSpace = %d, %v", n, err)
	}
}

func TestSetMaxTranscodesAtRuntime(t *testing.T) {
	m := fakeManager(t, nil)
	start := func() (*Session, error) {
		return m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
	}
	var running []*Session
	for range 2 {
		s, err := start()
		if err != nil {
			t.Fatal(err)
		}
		running = append(running, s)
	}
	m.SetMaxTranscodes(1)
	if m.MaxTranscodes() != 1 {
		t.Fatalf("MaxTranscodes = %d", m.MaxTranscodes())
	}
	for _, s := range running {
		if !s.running() {
			t.Fatal("lowering the limit stopped a running session")
		}
	}
	if _, err := start(); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	m.SetMaxTranscodes(0) // ignored
	if m.MaxTranscodes() != 1 {
		t.Fatalf("n<1 changed the limit to %d", m.MaxTranscodes())
	}
	m.SetMaxTranscodes(3)
	if _, err := start(); err != nil {
		t.Fatalf("third session after raising: %v", err)
	}
}

// Alive tells whether a session is still there without marking it as used:
// status pages call it, and that must not keep an abandoned session alive.
func TestAliveDoesNotTouch(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	m := fakeManager(t, clock)
	s, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Alive(s.ID) {
		t.Fatal("new session not alive")
	}
	clock.Add(40 * time.Second)
	if !m.Alive(s.ID) {
		t.Fatal("session not alive after 40 s")
	}
	// 61 s after the start: idle, even though Alive was called at 40 s.
	clock.Add(21 * time.Second)
	if m.Alive(s.ID) {
		t.Fatal("idle session (not reaped yet) still alive")
	}
	m.Reap()
	if has(m, s.ID) {
		t.Fatal("Alive extended the session's life: not reaped")
	}
	if m.Alive(s.ID) || m.Alive("unknown") {
		t.Fatal("reaped or unknown session alive")
	}
}

// A finished session (ENDLIST) is alive for as long as Reap keeps it.
func TestAliveFinishedSession(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	t.Setenv("YOMI_FAKE_FFMPEG", "exit")
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0], Now: clock.Now})
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.done
	clock.Add(29 * time.Minute)
	if !m.Alive(s.ID) {
		t.Fatal("finished session not alive after 29 min")
	}
	clock.Add(2 * time.Minute)
	if m.Alive(s.ID) {
		t.Fatal("finished session alive past the finished idle timeout")
	}
}

func TestTooManySessions(t *testing.T) {
	t.Setenv("YOMI_FAKE_FFMPEG", "1")
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0], MaxTranscodes: 2, MaxSessions: 3})
	var ids []string
	for range 3 {
		s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	// Remux counts towards the total, not only video.
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("err = %v, want ErrTooManySessions", err)
	}
	m.Stop(ids[0])
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("after a stop: %v", err)
	}
}

func TestReapStopsNewestSessionWhenDiskRunsLow(t *testing.T) {
	t.Setenv("YOMI_FAKE_FFMPEG", "1")
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	var mu sync.Mutex
	free := uint64(10 << 30)
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: os.Args[0], MaxTranscodes: 2, Now: clock.Now,
		FreeSpace: func(string) (uint64, error) { mu.Lock(); defer mu.Unlock(); return free, nil }})
	setFree := func(n uint64) { mu.Lock(); free = n; mu.Unlock() }
	older, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	clock.Add(time.Second)
	newer, err := m.Start(context.Background(), "/m/b.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}

	// Below the start minimum but above the stop floor: running sessions go on.
	setFree(DefaultMinFree - 1)
	m.Reap()
	if !has(m, older.ID) || !has(m, newer.ID) {
		t.Fatal("a session was stopped above the stop floor")
	}
	// Below the floor: one session per round, the newest first.
	setFree(DefaultMinFree/2 - 1)
	m.Reap()
	if has(m, newer.ID) || !has(m, older.ID) {
		t.Fatalf("after one round: newer %v, older %v; want only the newer stopped", has(m, newer.ID), has(m, older.ID))
	}
	m.Reap()
	if has(m, older.ID) {
		t.Fatal("older session not stopped in the next round")
	}
}

// Running: ffmpeg still works on the session (as Start counts slots); it
// does not mark the session as used.
func TestRunning(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	m := fakeManager(t, clock)
	s, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Running(s.ID) {
		t.Fatal("new session not running")
	}
	clock.Add(40 * time.Second)
	m.Running(s.ID)
	clock.Add(21 * time.Second)
	m.Reap()
	if has(m, s.ID) {
		t.Fatal("Running extended the session's life: not reaped")
	}
	if m.Running(s.ID) || m.Running("unknown") {
		t.Fatal("reaped or unknown session running")
	}

	// A session whose ffmpeg finished exists (alive) but is not running.
	t.Setenv("YOMI_FAKE_FFMPEG", "exit")
	f, err := m.Start(context.Background(), "/m/a.mkv", videoDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	<-f.done
	if m.Running(f.ID) || !m.Alive(f.ID) {
		t.Fatalf("finished session: running %v alive %v, want false true", m.Running(f.ID), m.Alive(f.ID))
	}
}
