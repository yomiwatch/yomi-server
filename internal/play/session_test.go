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
	switch os.Getenv("YOMI_FAKE_FFMPEG") {
	case "1", "exit":
		if len(os.Args) > 1 {
			_ = os.WriteFile(os.Args[len(os.Args)-1], []byte("#EXTM3U\n"), 0o644)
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
	if cfg.FreeSpace == nil { // tests hangen niet af van de vrije ruimte op deze machine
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
	if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "oud", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "los.m4s"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustManager(t, ManagerConfig{Dir: dir})
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != markerFile {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}

	// Lege map: marker wordt geschreven.
	empty := t.TempDir()
	mustManager(t, ManagerConfig{Dir: empty})
	if _, err := os.Stat(filepath.Join(empty, markerFile)); err != nil {
		t.Fatalf("marker niet geschreven: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "nieuw")
	mustManager(t, ManagerConfig{Dir: missing})
	if _, err := os.Stat(filepath.Join(missing, markerFile)); err != nil {
		t.Fatalf("map/marker niet aangemaakt: %v", err)
	}
}

func TestNewManagerRejectsUnsafeDir(t *testing.T) {
	foreign := t.TempDir()
	keep := filepath.Join(foreign, "belangrijk.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", "/", "//", "relatief/pad", foreign} {
		if m, err := NewManager(ManagerConfig{Dir: dir}); err == nil {
			m.Close()
			t.Errorf("Dir %q geaccepteerd", dir)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("bestand verwijderd: %v", err)
	}
	if _, err := os.Stat(filepath.Join(foreign, markerFile)); !os.IsNotExist(err) {
		t.Fatal("marker geschreven in vreemde map")
	}
}

func TestStartAfterClose(t *testing.T) {
	m := fakeManager(t, nil)
	m.Close()
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, wil ErrClosed", err)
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
		t.Fatalf("slot niet vrijgegeven: %v", err)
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
	m := mustManager(t, ManagerConfig{Dir: t.TempDir(), FFmpeg: "sh"})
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
			t.Fatal("seg0.m4s niet binnen 10 s")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "init.mp4")); err != nil {
		t.Fatal(err)
	}
}

// has kijkt of een sessie nog bestaat zonder haar als gebruikt te markeren.
func has(m *Manager, id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[id]
	return ok
}

// Een klaar ompakken (ENDLIST) krijgt geen verzoeken meer zolang de speler
// pauzeert; zo'n sessie blijft 30 minuten staan, een lopende maar 60 s.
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
		t.Fatalf("nep-ffmpeg faalde: %v", s.Err())
	}
	clock.Add(61 * time.Second)
	m.Reap()
	if !has(m, s.ID) {
		t.Fatal("klare sessie na 61 s opgeruimd")
	}
	clock.Add(28 * time.Minute)
	m.Reap()
	if !has(m, s.ID) {
		t.Fatal("klare sessie na 29 min opgeruimd")
	}
	clock.Add(time.Minute)
	m.Reap()
	if has(m, s.ID) {
		t.Fatal("klare sessie na 30 min niet opgeruimd")
	}
}

// Een mislukte ffmpeg houdt de korte time-out.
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
		t.Fatal("mislukte sessie niet na 61 s opgeruimd")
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
		t.Fatalf("err = %v, wil ErrNoSpace", err)
	}
	if asked != dir {
		t.Fatalf("vrije ruimte gevraagd voor %q, wil %q", asked, dir)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 { // alleen de marker
		t.Fatalf("sessiemap aangemaakt: %v", entries)
	}
	free = 3 << 30
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("met 3 GiB vrij: %v", err)
	}
	// Kan de ruimte niet bepaald worden, dan niet blokkeren.
	free, freeErr = 0, errors.New("statfs mislukt")
	if _, err := m.Start(context.Background(), "/m/a.mkv", remuxDecision, 0, hw.Hardware{Kind: "cpu"}); err != nil {
		t.Fatalf("bij fout van FreeSpace: %v", err)
	}
}

func TestDefaultFreeSpace(t *testing.T) {
	n, err := freeSpace(t.TempDir())
	if err != nil || n == 0 {
		t.Fatalf("freeSpace = %d, %v", n, err)
	}
}
