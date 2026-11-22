package play

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flowan/yomi-server/internal/hw"
)

// TestMain laat het testbinary zich ook gedragen als nep-ffmpeg: met
// YOMI_FAKE_FFMPEG=1 schrijft het index.m3u8 in de uitvoermap (laatste argument)
// en slaapt daarna lang, zodat sessietests niet van ffmpeg afhangen.
func TestMain(m *testing.M) {
	if os.Getenv("YOMI_FAKE_FFMPEG") == "1" {
		if len(os.Args) > 1 {
			_ = os.WriteFile(os.Args[len(os.Args)-1], []byte("#EXTM3U\n"), 0o644)
		}
		time.Sleep(time.Hour)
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
	m := NewManager(cfg)
	t.Cleanup(m.Close)
	return m
}

var (
	videoDecision = Decision{Method: "video", VideoCodec: "h264", AudioIndex: -1, SubtitleIndex: -1, SourceVideoCodec: "av1", SourceWidth: 1920}
	remuxDecision = Decision{Method: "ompakken", VideoCopy: true, VideoCodec: "copy", AudioIndex: 1, AudioCodec: "copy", AudioChannels: 2, SubtitleIndex: -1, SourceVideoCodec: "h264", SourceWidth: 320}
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
		t.Fatal("sessie na 30 s al opgeruimd")
	}
	// Get heeft de sessie aangeraakt; 61 s later is ze idle.
	clock.Add(61 * time.Second)
	m.Reap()
	if _, ok := m.Get(s.ID); ok {
		t.Fatal("sessie niet opgeruimd")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("proces draait nog")
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("map bestaat nog: %v", err)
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
		t.Fatalf("err = %v, wil ErrBusy", err)
	}
	// Ompakken telt niet mee.
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if s.IsVideo {
		t.Fatal("ompakken telt als video")
	}
}

func TestStartupClearsDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "oud", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "los.m4s"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	NewManager(ManagerConfig{Dir: dir}).Close()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}

	missing := filepath.Join(t.TempDir(), "nieuw")
	NewManager(ManagerConfig{Dir: missing}).Close()
	if fi, err := os.Stat(missing); err != nil || !fi.IsDir() {
		t.Fatalf("map niet aangemaakt: %v", err)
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
			t.Errorf("Path(%q) toegestaan", name)
		}
	}
}

func TestWaitReadyReportsFailure(t *testing.T) {
	m := NewManager(ManagerConfig{Dir: t.TempDir(), FFmpeg: "sh"})
	t.Cleanup(m.Close)
	// BuildArgs begint met -nostdin; sh faalt daarop met een foutmelding op stderr.
	s, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err == nil {
		t.Fatal("geen fout")
	}
	if s.Err() == nil {
		t.Fatal("Err() leeg na mislukken")
	}
}

func TestIntegrationRemux(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg niet gevonden")
	}
	src := filepath.Join(t.TempDir(), "test.mkv")
	gen := exec.Command(ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=8",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=8",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("testbestand maken: %v\n%s", err, out)
	}

	m := NewManager(ManagerConfig{Dir: t.TempDir(), FFmpeg: ffmpeg})
	t.Cleanup(m.Close)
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
			t.Fatal("seg0.m4s niet binnen 10 s")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "init.mp4")); err != nil {
		t.Fatal(err)
	}
}
