package play

import (
	"bytes"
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

	"github.com/yomiwatch/yomi-server/internal/hw"
)

// ErrClosed means the Manager has been closed.
var ErrClosed = errors.New("session manager has stopped")

// markerFile marks a folder as a Yomi transcode folder; only then is its
// content cleaned up at startup.
const markerFile = ".yomi-transcode"

// ErrNoSpace means the transcode folder is (nearly) full.
var ErrNoSpace = errors.New("not enough space in the transcode folder; free up space or choose a larger folder")

// DefaultMinFree is the minimum free space needed to start a session.
const DefaultMinFree = 2 << 30 // 2 GiB

// ErrBusy means the maximum number of concurrent video transcodes has been reached.
var ErrBusy = errors.New("too many concurrent video transcodes, try again later")

// ErrTooManySessions means the maximum number of running sessions (of any
// kind) has been reached.
var ErrTooManySessions = errors.New("too many concurrent playback sessions, try again later")

// DefaultMaxSessions bounds the running sessions of any kind (remux and
// audio transcodes too): each is an ffmpeg process that reads the source
// and fills the transcode folder.
const DefaultMaxSessions = 8

const (
	stderrTail   = 4096
	reapInterval = 10 * time.Second
	readyPoll    = 100 * time.Millisecond
)

// secondSegmentWait bounds how long WaitReady waits for a second segment
// once the playlist exists (a var for tests).
var secondSegmentWait = 3 * time.Second

// ManagerConfig configures a Manager. Zero values get defaults.
type ManagerConfig struct {
	Dir           string        // folder for sessions, e.g. /transcode
	FFmpeg        string        // default "ffmpeg"
	MaxTranscodes int           // default 2
	MaxSessions   int           // running sessions of any kind; default DefaultMaxSessions
	IdleTimeout   time.Duration // default 60 s, for sessions whose ffmpeg is still running
	// FinishedIdleTimeout applies to sessions whose ffmpeg finished cleanly
	// (playlist with ENDLIST): the player then fetches nothing while it is
	// paused. Default 30 minutes.
	FinishedIdleTimeout time.Duration
	MinFree             uint64                           // default DefaultMinFree
	FreeSpace           func(dir string) (uint64, error) // default statfs
	Now                 func() time.Time
}

// Manager manages HLS sessions: one ffmpeg process per session.
type Manager struct {
	cfg ManagerConfig
	ctx context.Context // ffmpeg lives under this context, not under the request's

	mu       sync.Mutex
	sessions map[string]*Session
	closed   bool
}

// Session is one running (or finished) HLS transcode.
type Session struct {
	ID      string
	Dir     string
	IsVideo bool // counts towards MaxTranscodes
	started time.Time

	cancel   context.CancelFunc
	done     chan struct{}
	stderr   *tailBuffer
	err      error     // set before close(done)
	lastUsed time.Time // under Manager.mu
	stopOnce sync.Once
}

// NewManager creates a Manager and empties Dir (the folder itself stays, it
// may be a mount), so sessions from a previous run do not linger. Dir must
// be absolute, not "/", and empty or already marked with markerFile; a
// folder with other files is never emptied.
func NewManager(cfg ManagerConfig) (*Manager, error) {
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.MaxTranscodes <= 0 {
		cfg.MaxTranscodes = 2
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = DefaultMaxSessions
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
		return fmt.Errorf("transcode folder %q is invalid; choose an absolute path other than /", dir)
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create transcode folder: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read transcode folder: %w", err)
	}
	marked := slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == markerFile })
	if !marked && len(entries) > 0 {
		return fmt.Errorf("transcode folder %s contains other files; choose an empty folder", dir)
	}
	for _, e := range entries {
		if e.Name() == markerFile {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			slog.Warn("cleaning up old session failed", "path", e.Name(), "err", err)
		}
	}
	if !marked {
		if err := os.WriteFile(filepath.Join(dir, markerFile), nil, 0o644); err != nil {
			return fmt.Errorf("mark transcode folder: %w", err)
		}
	}
	return nil
}

// Start begins a new session. ctx is only checked before starting; the
// process then lives under the Manager.
func (m *Manager) Start(ctx context.Context, filePath string, d Decision, startS float64, hwInfo hw.Hardware) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	isVideo := d.Method == "video"
	if !m.FreeSpaceOK() {
		return nil, ErrNoSpace
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	running, video := 0, 0
	for _, s := range m.sessions {
		if s.running() {
			running++
			if s.IsVideo {
				video++
			}
		}
	}
	if isVideo && video >= m.cfg.MaxTranscodes { // read under m.mu, see SetMaxTranscodes
		return nil, ErrBusy
	}
	if running >= m.cfg.MaxSessions {
		return nil, ErrTooManySessions
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(m.cfg.Dir, id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create session folder: %w", err)
	}

	pctx, cancel := context.WithCancel(m.ctx)
	cmd := exec.CommandContext(pctx, m.cfg.FFmpeg, BuildArgs(filePath, d, startS, hwInfo, dir)...)
	cmd.WaitDelay = 5 * time.Second
	now := m.cfg.Now()
	s := &Session{ID: id, Dir: dir, IsVideo: isVideo, started: now, cancel: cancel, done: make(chan struct{}),
		stderr: &tailBuffer{}, lastUsed: now}
	cmd.Stderr = s.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("start ffmpeg: %w", err)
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

// SetMaxTranscodes changes the maximum number of concurrent video
// transcodes. It applies to sessions started from now on; lowering it never
// stops running sessions. n < 1 is ignored (callers validate the range).
func (m *Manager) SetMaxTranscodes(n int) {
	if n < 1 {
		return
	}
	m.mu.Lock()
	m.cfg.MaxTranscodes = n
	m.mu.Unlock()
}

// FreeSpaceOK reports whether the transcode folder has at least the
// minimum free space a session needs. When the free space cannot be
// determined it reports true, as Start does not block then either.
func (m *Manager) FreeSpaceOK() bool {
	free, err := m.cfg.FreeSpace(m.cfg.Dir)
	if err != nil {
		slog.Warn("free space in the transcode folder unknown", "err", err)
		return true
	}
	return free >= m.cfg.MinFree
}

// MaxTranscodes returns the current maximum of concurrent video transcodes.
func (m *Manager) MaxTranscodes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.MaxTranscodes
}

// Get looks up a session and marks it as used.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if ok {
		s.lastUsed = m.cfg.Now()
	}
	return s, ok
}

// Alive reports whether a session exists and is not idle beyond its
// timeout (so Reap would not stop it now). Unlike Get it does not mark the
// session as used, so status pages do not keep abandoned sessions alive.
func (m *Manager) Alive(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return ok && !m.idle(s, m.cfg.Now())
}

// Running reports whether a session exists and its ffmpeg is still
// running, as Start counts transcode slots. Like Alive it does not mark
// the session as used.
func (m *Manager) Running(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return ok && s.running()
}

// idle reports whether s has not been used for longer than its timeout:
// IdleTimeout, or FinishedIdleTimeout if ffmpeg finished cleanly. Under m.mu.
func (m *Manager) idle(s *Session, now time.Time) bool {
	limit := m.cfg.IdleTimeout
	if s.finishedOK() {
		limit = m.cfg.FinishedIdleTimeout
	}
	return now.Sub(s.lastUsed) > limit
}

// Stop ends a session and removes its folder. Calling it more than once is fine.
func (m *Manager) Stop(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if ok {
		s.stop()
	}
}

// Reap stops sessions that have not been used for longer than IdleTimeout
// (or FinishedIdleTimeout if ffmpeg finished cleanly). When the transcode
// folder runs out of space (below half of MinFree, so sessions are not
// stopped as soon as new ones are refused), it also stops the newest
// running session: one per round, as stopping one frees its space.
func (m *Manager) Reap() {
	low := m.diskLow()
	var stop []*Session
	m.mu.Lock()
	// Decide and remove under the lock, so a concurrent Get does not return
	// a session that is stopped right after.
	now := m.cfg.Now()
	var newest *Session
	for id, s := range m.sessions {
		if m.idle(s, now) {
			stop = append(stop, s)
			delete(m.sessions, id)
		} else if low && s.running() && (newest == nil || s.started.After(newest.started)) {
			newest = s
		}
	}
	if newest != nil {
		slog.Warn("transcode folder almost full: stopping the newest playback session", "session", newest.ID)
		stop = append(stop, newest)
		delete(m.sessions, newest.ID)
	}
	m.mu.Unlock()
	for _, s := range stop {
		s.stop()
	}
}

// diskLow reports whether the transcode folder has less than half of
// MinFree left. Unknown free space is not low (as in FreeSpaceOK).
func (m *Manager) diskLow() bool {
	free, err := m.cfg.FreeSpace(m.cfg.Dir)
	return err == nil && free < m.cfg.MinFree/2
}

// Run calls Reap every 10 s until ctx is done and then stops all sessions.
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

// Close stops all sessions; after that Start returns ErrClosed.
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
			slog.Warn("cleaning up session folder failed", "session", s.ID, "err", err)
		}
	})
}

// finishedOK reports whether ffmpeg finished without an error.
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

// Path returns the path of a session file; only the playlist, the init
// segment and media segments are allowed.
func (s *Session) Path(name string) (string, bool) {
	if !sessionFile.MatchString(name) {
		return "", false
	}
	return filepath.Join(s.Dir, name), true
}

// WaitReady waits until index.m3u8 exists, or returns an error if ffmpeg
// stops before the playlist is there. If ctx ends first it returns
// ctx.Err() (for example context.DeadlineExceeded): ffmpeg may still be
// working, so that is not a definite failure.
//
// Once the playlist exists it waits up to secondSegmentWait more for a
// second segment (or the end of the playlist): hls.js reloads a live
// playlist after its last segment's duration, which with a single segment
// is exactly when the buffer runs out, so playback would stall there.
func (s *Session) WaitReady(ctx context.Context) error {
	playlist := filepath.Join(s.Dir, "index.m3u8")
	t := time.NewTicker(readyPoll)
	defer t.Stop()
	for {
		if _, err := os.Stat(playlist); err == nil {
			s.waitSecondSegment(ctx, playlist, t.C)
			return nil
		}
		select {
		case <-s.done:
			if _, err := os.Stat(playlist); err == nil {
				return nil
			}
			if s.err != nil {
				return fmt.Errorf("ffmpeg stopped: %w", s.err)
			}
			return errors.New("ffmpeg stopped without a playlist")
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// waitSecondSegment returns once playlist lists two segments or has ended,
// ffmpeg has stopped, ctx is done, or secondSegmentWait has passed.
func (s *Session) waitSecondSegment(ctx context.Context, playlist string, tick <-chan time.Time) {
	deadline := time.NewTimer(secondSegmentWait)
	defer deadline.Stop()
	for {
		if b, err := os.ReadFile(playlist); err == nil &&
			(bytes.Count(b, []byte("#EXTINF")) >= 2 || bytes.Contains(b, []byte("#EXT-X-ENDLIST"))) {
			return
		}
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-tick:
		}
	}
}

// Err returns ffmpeg's error after the process has stopped (nil while it is
// running or if it finished cleanly).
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

// tailBuffer keeps the last stderrTail bytes.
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
