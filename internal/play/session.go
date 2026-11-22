package play

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/flowan/yomi-server/internal/hw"
)

// ErrClosed betekent dat de Manager gesloten is.
var ErrClosed = errors.New("sessiebeheer is gestopt")

// markerFile markeert een map als transcodemap van Yomi; alleen dan wordt
// de inhoud bij het opstarten opgeruimd.
const markerFile = ".yomi-transcode"

// ErrNoSpace betekent dat de transcodemap (bijna) vol is.
var ErrNoSpace = errors.New("te weinig ruimte in de transcodemap; maak ruimte vrij of kies een grotere map")

// DefaultMinFree is de vrije ruimte die er minimaal moet zijn om een sessie te starten.
const DefaultMinFree = 2 << 30 // 2 GiB

// ErrBusy betekent dat het maximum aantal gelijktijdige video-omzettingen bereikt is.
var ErrBusy = errors.New("te veel gelijktijdige video-omzettingen, probeer het later opnieuw")

const (
	stderrTail   = 4096
	reapInterval = 10 * time.Second
	readyPoll    = 100 * time.Millisecond
)

// ManagerConfig configureert een Manager. Nulwaarden krijgen standaarden.
type ManagerConfig struct {
	Dir           string        // map voor sessies, bijv. /transcode
	FFmpeg        string        // standaard "ffmpeg"
	MaxTranscodes int           // standaard 2
	IdleTimeout   time.Duration // standaard 60 s, voor sessies waarvan ffmpeg nog loopt
	// FinishedIdleTimeout geldt voor sessies waarvan ffmpeg netjes klaar is
	// (playlist met ENDLIST): de speler haalt dan niets meer op zolang hij
	// pauzeert. Standaard 30 minuten.
	FinishedIdleTimeout time.Duration
	MinFree             uint64                           // standaard DefaultMinFree
	FreeSpace           func(dir string) (uint64, error) // standaard statfs
	Now                 func() time.Time
}

// Manager beheert HLS-sessies: één ffmpeg-proces per sessie.
type Manager struct {
	cfg ManagerConfig
	ctx context.Context // ffmpeg leeft onder deze context, niet onder die van het verzoek

	mu       sync.Mutex
	sessions map[string]*Session
	closed   bool
}

// Session is één lopende (of klaar zijnde) HLS-omzetting.
type Session struct {
	ID      string
	Dir     string
	IsVideo bool // telt mee voor MaxTranscodes

	cancel   context.CancelFunc
	done     chan struct{}
	stderr   *tailBuffer
	err      error     // gezet vóór close(done)
	lastUsed time.Time // onder Manager.mu
	stopOnce sync.Once
}

// NewManager maakt een Manager en maakt Dir leeg (de map zelf blijft, het kan
// een mount zijn), zodat sessies van een vorige run niet blijven slingeren.
// Dir moet absoluut zijn, niet "/", en leeg of al gemarkeerd met markerFile;
// een map met andere bestanden wordt nooit leeggemaakt.
func NewManager(cfg ManagerConfig) (*Manager, error) {
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.MaxTranscodes <= 0 {
		cfg.MaxTranscodes = 2
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 60 * time.Second
	}
	if cfg.FinishedIdleTimeout <= 0 {
		cfg.FinishedIdleTimeout = 30 * time.Minute
	}
	if cfg.MinFree == 0 {
		cfg.MinFree = DefaultMinFree
	}
	if cfg.FreeSpace == nil {
		cfg.FreeSpace = freeSpace
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if err := prepareDir(cfg.Dir); err != nil {
		return nil, err
	}
	return &Manager{cfg: cfg, ctx: context.Background(), sessions: map[string]*Session{}}, nil
}

func prepareDir(dir string) error {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
		return fmt.Errorf("transcodemap %q is ongeldig; kies een absoluut pad dat niet / is", dir)
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("transcodemap aanmaken: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("transcodemap lezen: %w", err)
	}
	marked := slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == markerFile })
	if !marked && len(entries) > 0 {
		return fmt.Errorf("transcodemap %s bevat andere bestanden; kies een lege map", dir)
	}
	for _, e := range entries {
		if e.Name() == markerFile {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			slog.Warn("oude sessie opruimen mislukt", "pad", e.Name(), "err", err)
		}
	}
	if !marked {
		if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
			return fmt.Errorf("transcodemap markeren: %w", err)
		}
	}
	return nil
}

// Start begint een nieuwe sessie. ctx wordt alleen gecontroleerd vóór het
// starten; het proces leeft daarna onder de Manager.
func (m *Manager) Start(ctx context.Context, filePath string, d Decision, startS float64, hwInfo hw.Hardware) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	isVideo := d.Method == "video"
	if free, err := m.cfg.FreeSpace(m.cfg.Dir); err != nil {
		slog.Warn("vrije ruimte in de transcodemap onbekend", "err", err)
	} else if free < m.cfg.MinFree {
		return nil, ErrNoSpace
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	if isVideo {
		n := 0
		for _, s := range m.sessions {
			if s.IsVideo && s.running() {
				n++
			}
		}
		if n >= m.cfg.MaxTranscodes {
			return nil, ErrBusy
		}
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(m.cfg.Dir, id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, fmt.Errorf("sessiemap aanmaken: %w", err)
	}

	pctx, cancel := context.WithCancel(m.ctx)
	cmd := exec.CommandContext(pctx, m.cfg.FFmpeg, BuildArgs(filePath, d, startS, hwInfo, dir)...)
	cmd.WaitDelay = 5 * time.Second
	s := &Session{ID: id, Dir: dir, IsVideo: isVideo, cancel: cancel, done: make(chan struct{}),
		stderr: &tailBuffer{}, lastUsed: m.cfg.Now()}
	cmd.Stderr = s.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("ffmpeg starten: %w", err)
	}
	go func() {
		err := cmd.Wait()
		if err != nil {
			if tail := strings.TrimSpace(s.stderr.String()); tail != "" {
				err = fmt.Errorf("%w: %s", err, tail)
			}
		}
		s.err = err
		close(s.done)
	}()
	m.sessions[id] = s
	return s, nil
}

// Get zoekt een sessie op en markeert haar als gebruikt.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if ok {
		s.lastUsed = m.cfg.Now()
	}
	return s, ok
}

// Stop beëindigt een sessie en ruimt haar map op. Meermaals aanroepen mag.
func (m *Manager) Stop(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if ok {
		s.stop()
	}
}

// Reap stopt sessies die langer dan IdleTimeout (of FinishedIdleTimeout als
// ffmpeg netjes klaar is) niet gebruikt zijn.
func (m *Manager) Reap() {
	var idle []*Session
	m.mu.Lock()
	// Binnen de lock beslissen en verwijderen, zodat een gelijktijdige Get
	// geen sessie teruggeeft die daarna alsnog gestopt wordt.
	now := m.cfg.Now()
	for id, s := range m.sessions {
		limit := m.cfg.IdleTimeout
		if s.finishedOK() {
			limit = m.cfg.FinishedIdleTimeout
		}
		if now.Sub(s.lastUsed) > limit {
			idle = append(idle, s)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	for _, s := range idle {
		s.stop()
	}
}

// Run roept elke 10 s Reap aan tot ctx klaar is en stopt dan alle sessies.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(reapInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.Close()
			return
		case <-t.C:
			m.Reap()
		}
	}
}

// Close stopt alle sessies; daarna geeft Start ErrClosed.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	all := m.sessions
	m.sessions = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		s.stop()
	}
}

func (s *Session) stop() {
	s.stopOnce.Do(func() {
		s.cancel()
		<-s.done
		if err := os.RemoveAll(s.Dir); err != nil {
			slog.Warn("sessiemap opruimen mislukt", "sessie", s.ID, "err", err)
		}
	})
}

// finishedOK meldt of ffmpeg zonder fout klaar is.
func (s *Session) finishedOK() bool {
	select {
	case <-s.done:
		return s.err == nil
	default:
		return false
	}
}

func (s *Session) running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

var sessionFile = regexp.MustCompile(`^(index\.m3u8|init\.mp4|seg[0-9]+\.m4s)$`)

// Path geeft het pad van een sessiebestand; alleen de playlist, het
// init-segment en mediasegmenten zijn toegestaan.
func (s *Session) Path(name string) (string, bool) {
	if !sessionFile.MatchString(name) {
		return "", false
	}
	return filepath.Join(s.Dir, name), true
}

// WaitReady wacht tot index.m3u8 bestaat, of geeft een fout als ffmpeg stopt
// voordat de playlist er is.
func (s *Session) WaitReady(ctx context.Context) error {
	playlist := filepath.Join(s.Dir, "index.m3u8")
	t := time.NewTicker(readyPoll)
	defer t.Stop()
	for {
		if _, err := os.Stat(playlist); err == nil {
			return nil
		}
		select {
		case <-s.done:
			if _, err := os.Stat(playlist); err == nil {
				return nil
			}
			if s.err != nil {
				return fmt.Errorf("ffmpeg gestopt: %w", s.err)
			}
			return errors.New("ffmpeg gestopt zonder playlist")
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Err geeft de fout van ffmpeg nadat het proces gestopt is (nil zolang het loopt
// of als het netjes klaar is).
func (s *Session) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// tailBuffer bewaart de laatste stderrTail bytes.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - stderrTail; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
