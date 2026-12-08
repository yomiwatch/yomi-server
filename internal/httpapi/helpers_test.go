package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

func TestMain(m *testing.M) {
	accounts.PasswordIterations = 1000 // fast tests; accounts.TestPasswordIterationsDefault checks the real value
	os.Exit(m.Run())
}

const probeH264 = `{"format":{"format_name":"matroska,webm","duration":"6000.0","bit_rate":"5000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"nld"},"disposition":{"default":1}},
{"index":2,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"nld"}},
{"index":3,"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","tags":{"language":"eng"}}]}`

const probeHEVC = `{"format":{"format_name":"matroska,webm","duration":"3000.0"},
"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","profile":"Main","width":1920,"height":1080,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2}]}`

const probeNoVideo = `{"format":{"format_name":"matroska,webm","duration":"3000.0"},
"streams":[{"index":0,"codec_type":"audio","codec_name":"aac","channels":2}]}`

// --- fake dependencies ---

type startCall struct {
	path   string
	d      play.Decision
	startS float64
	hw     hw.Hardware
}

type fakePlayer struct {
	mu       sync.Mutex
	dir      string
	n        int
	calls    []startCall
	stopped  []string
	sessions map[string]*fakeStream
	startErr error
	readyErr error
	// readyErrs gives the WaitReady error per Start (in order); after that readyErr applies.
	readyErrs []error
	gets      []string
	// startHook runs at the start of every Start (before the lock).
	startHook func()
	max       int
	diskFull  bool // FreeSpaceOK reports false
	// idle marks sessions as idle beyond their timeout but not reaped yet:
	// they exist, but Alive reports false.
	idle map[string]bool
	// finished marks sessions whose ffmpeg has exited: they exist (and may
	// be alive), but Running reports false.
	finished map[string]bool
	// slowHook runs (outside the lock) in FreeSpaceOK and Stop, which
	// touch the disk in the real player.
	slowHook   func()
	freeChecks int // calls of FreeSpaceOK
}

func (p *fakePlayer) FreeSpaceOK() bool {
	p.mu.Lock()
	hook := p.slowHook
	p.freeChecks++
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.diskFull
}

type fakeStream struct {
	id, dir  string
	readyErr error
}

func (s *fakeStream) SessionID() string { return s.id }

var fakeNameRe = regexp.MustCompile(`^(index\.m3u8|init\.mp4|seg[0-9]+\.m4s)$`)

func (s *fakeStream) Path(name string) (string, bool) {
	if !fakeNameRe.MatchString(name) {
		return "", false
	}
	return filepath.Join(s.dir, name), true
}

func (s *fakeStream) WaitReady(ctx context.Context) error { return s.readyErr }

func (p *fakePlayer) Start(ctx context.Context, path string, d play.Decision, startS float64, h hw.Hardware) (Stream, error) {
	if p.startHook != nil {
		p.startHook()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startErr != nil {
		return nil, p.startErr
	}
	p.n++
	p.calls = append(p.calls, startCall{path, d, startS, h})
	id := "sess" + string(rune('a'+p.n))
	dir := filepath.Join(p.dir, id)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "index.m3u8"), []byte("#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\nseg0.m4s\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "seg0.m4s"), []byte("segment"), 0o644)
	readyErr := p.readyErr
	if len(p.readyErrs) > 0 {
		readyErr, p.readyErrs = p.readyErrs[0], p.readyErrs[1:]
	}
	s := &fakeStream{id: id, dir: dir, readyErr: readyErr}
	p.sessions[id] = s
	return s, nil
}

func (p *fakePlayer) Get(id string) (Stream, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gets = append(p.gets, id)
	s, ok := p.sessions[id]
	if !ok {
		return nil, false
	}
	return s, true
}

func (p *fakePlayer) Alive(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.sessions[id]
	return ok && !p.idle[id]
}

func (p *fakePlayer) Running(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.sessions[id]
	return ok && !p.finished[id]
}

func (p *fakePlayer) Stop(id string) {
	p.mu.Lock()
	hook := p.slowHook
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped = append(p.stopped, id)
	delete(p.sessions, id)
}

func (p *fakePlayer) lastCall(t *testing.T) startCall {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) == 0 {
		t.Fatal("player.Start not called")
	}
	return p.calls[len(p.calls)-1]
}

type fakeConnect struct {
	auth     *auth.Service
	now      func() time.Time
	claimErr error
	claimed  []string
	targets  []auth.PairingTarget // per Claim call
	key      string
	status   connect.ConnectStatus

	// Internet access: internet is what Internet() reports, except Port,
	// which comes from the internet_port setting in db (as the real
	// service, which owns that setting, reads it at its start).
	db         *sql.DB
	rd         *sql.DB // reads the setting, so a write transaction does not block it (the real one is in memory)
	internet   connect.InternetStatus
	setPorts   []int // per SetInternetPort call
	setErr     error
	reach      connect.Reachability
	reachErr   error
	reachPorts []int    // per CheckReachability call
	proofs     []string // nonces per Proof call
	proofErr   error
	hostless   bool // Hostname() is "" (not registered at Connect)
}

func (c *fakeConnect) Proof(nonce string) (string, error) {
	c.proofs = append(c.proofs, nonce)
	if c.proofErr != nil {
		return "", c.proofErr
	}
	return "sig-" + nonce, nil
}

func (c *fakeConnect) LANHostname() string {
	if c.internet.LANSupported {
		return "lan." + c.Hostname()
	}
	return ""
}

func (c *fakeConnect) Internet() connect.InternetStatus {
	in := c.internet
	in.Port = 0
	var v string
	if err := c.rd.QueryRow(`SELECT value FROM settings WHERE key = 'internet_port'`).Scan(&v); err == nil {
		in.Port, _ = strconv.Atoi(v)
	}
	return in
}

func (c *fakeConnect) SetInternetPort(ctx context.Context, port int) error {
	c.setPorts = append(c.setPorts, port)
	if c.setErr != nil {
		return c.setErr
	}
	if port == 0 {
		_, err := c.db.ExecContext(ctx, `DELETE FROM settings WHERE key = 'internet_port'`)
		return err
	}
	_, err := c.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES('internet_port', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.Itoa(port))
	return err
}

func (c *fakeConnect) CheckReachability(ctx context.Context, port int) (connect.Reachability, error) {
	c.reachPorts = append(c.reachPorts, port)
	return c.reach, c.reachErr
}

func (c *fakeConnect) Status() connect.ConnectStatus { return c.status }

func (c *fakeConnect) Claim(ctx context.Context, code string, t auth.PairingTarget) error {
	c.claimed = append(c.claimed, code)
	c.targets = append(c.targets, t)
	if c.claimErr != nil {
		return c.claimErr
	}
	return c.auth.RecordConnectClaim(ctx, code, c.now().Add(5*time.Minute), t, "")
}
func (c *fakeConnect) TMDBKey() string { return c.key }
func (c *fakeConnect) Hostname() string {
	if c.hostless {
		return ""
	}
	return "abc.yomi.direct"
}
func (c *fakeConnect) ID() string { return "abc" }

type fakeScanner struct {
	mu      sync.Mutex
	scanned []int64
	// scan, when set, does the scan instead (for example to add items).
	scan func(ctx context.Context, id int64) (scan.Result, error)
	// progress is what Progress reports.
	progress map[int64]scan.Progress
	// titles are the items ScanTitle was called for; scanTitle, when set,
	// does the title scan instead.
	titles    []int64
	scanTitle func(ctx context.Context, id int64) (scan.Result, error)
	// renumbered records the SetEpisodeNumber ({id, season, episode}) and
	// ClearEpisodeNumber ({id, -1, -1}) calls; renumber, when set, answers
	// them instead of {0, id}.
	renumbered [][3]int64
	renumber   func(ctx context.Context, id int64) (int64, int64, error)
}

func (s *fakeScanner) SetEpisodeNumber(ctx context.Context, id int64, season, episode int) (int64, int64, error) {
	return s.renumberCall(ctx, [3]int64{id, int64(season), int64(episode)})
}

func (s *fakeScanner) ClearEpisodeNumber(ctx context.Context, id int64) (int64, int64, error) {
	return s.renumberCall(ctx, [3]int64{id, -1, -1})
}

func (s *fakeScanner) renumberCall(ctx context.Context, call [3]int64) (int64, int64, error) {
	s.mu.Lock()
	s.renumbered = append(s.renumbered, call)
	fn := s.renumber
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, call[0])
	}
	return 0, call[0], nil
}

func (s *fakeScanner) ScanTitle(ctx context.Context, id int64) (scan.Result, error) {
	s.mu.Lock()
	s.titles = append(s.titles, id)
	fn := s.scanTitle
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	return scan.Result{Updated: 1}, nil
}

func (s *fakeScanner) ScanLibrary(ctx context.Context, id int64) (scan.Result, error) {
	s.mu.Lock()
	s.scanned = append(s.scanned, id)
	fn := s.scan
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	return scan.Result{Added: 1}, nil
}
func (s *fakeScanner) Progress() map[int64]scan.Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[int64]scan.Progress{}
	for k, v := range s.progress {
		out[k] = v
	}
	return out
}

func (s *fakeScanner) setProgress(lib int64, p *scan.Progress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.progress == nil {
		s.progress = map[int64]scan.Progress{}
	}
	if p == nil {
		delete(s.progress, lib)
	} else {
		s.progress[lib] = *p
	}
}

type fakeMatcher struct {
	mu            sync.Mutex
	enriched      int
	backfilled    int
	backfillLimit int
	assigned      [][2]int64
	err           error

	progDone, progTotal int
	progRunning         bool
	// enrichHook, when set, runs inside EnrichPending.
	enrichHook func(ctx context.Context)
	// refetched counts RefetchRatings calls; refetchHook, when set, runs
	// inside it and gives its error.
	refetched    int
	refetchAfter []int64 // the after of each call
	refetchRetry [][]int64
	refetchHook  func(ctx context.Context, after int64, save func(int64, []int64) error) error
	// mdRefetchAfter and mdRefetchRetry have the after and retry of each
	// RefetchMetadata call; mdRefetchHook, when set, runs inside it and
	// gives its error.
	mdRefetchAfter  []int64
	mdRefetchRetry  [][]int64
	mdRefetchHook   func(ctx context.Context, after int64, save func(int64, []int64) error) error
	mdDone, mdTotal int
	mdRunning       bool
}

func (m *fakeMatcher) RefetchMetadata(ctx context.Context, after int64, retry []int64, save func(int64, []int64) error) (int, error) {
	m.mu.Lock()
	m.mdRefetchAfter = append(m.mdRefetchAfter, after)
	m.mdRefetchRetry = append(m.mdRefetchRetry, append([]int64{}, retry...))
	hook := m.mdRefetchHook
	m.mu.Unlock()
	if hook != nil {
		return 0, hook(ctx, after, save)
	}
	return 0, nil
}

func (m *fakeMatcher) MetadataRefetchProgress() (int, int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mdDone, m.mdTotal, m.mdRunning
}

func (m *fakeMatcher) metadataRefetchCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.mdRefetchAfter)
}

func (m *fakeMatcher) metadataRetries() [][]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]int64(nil), m.mdRefetchRetry...)
}

func (m *fakeMatcher) metadataRefetchAfters() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]int64(nil), m.mdRefetchAfter...)
}

func (m *fakeMatcher) RefetchRatings(ctx context.Context, after int64, retry []int64, save func(int64, []int64) error) (int, error) {
	m.mu.Lock()
	m.refetched++
	m.refetchAfter = append(m.refetchAfter, after)
	m.refetchRetry = append(m.refetchRetry, append([]int64{}, retry...))
	hook := m.refetchHook
	m.mu.Unlock()
	if hook != nil {
		return 0, hook(ctx, after, save)
	}
	return 0, nil
}

func (m *fakeMatcher) RefetchProgress() (int, int, bool) { return 0, 0, false }

func (m *fakeMatcher) refetchCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refetched
}

func (m *fakeMatcher) setProgress(done, total int, running bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progDone, m.progTotal, m.progRunning = done, total, running
}

func (m *fakeMatcher) Progress() (int, int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.progDone, m.progTotal, m.progRunning
}

func (m *fakeMatcher) EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error) {
	m.mu.Lock()
	m.enriched++
	hook := m.enrichHook
	m.mu.Unlock()
	if hook != nil {
		hook(ctx)
		return tmdb.EnrichResult{}, ctx.Err()
	}
	return tmdb.EnrichResult{}, nil
}
func (m *fakeMatcher) BackfillRatings(ctx context.Context, limit int) (int, error) {
	m.mu.Lock()
	m.backfilled++
	m.backfillLimit = limit
	m.mu.Unlock()
	return 0, nil
}
func (m *fakeMatcher) Assign(ctx context.Context, itemID, tmdbID int64) error {
	m.assigned = append(m.assigned, [2]int64{itemID, tmdbID})
	return m.err
}

// --- test environment ---

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	t       *testing.T
	api     *API
	h       http.Handler // the port's handler (Handler)
	db      *sql.DB
	auth    *auth.Service
	player  *fakePlayer
	connect *fakeConnect
	scanner *fakeScanner
	matcher *fakeMatcher
	clock   *clock
	media   string
	images  string
	lib     int64

	subMu   sync.Mutex
	subs    []int
	subHook func(ctx context.Context, path string, index int, w io.Writer) error

	adminCookie *http.Cookie
	loginN      int
	cfg         Config
}

func newEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	// A file, as in production: one writer connection plus read-only
	// connections, so every test also covers which handle reads go to.
	dbPath := filepath.Join(t.TempDir(), "yomi.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	rd, err := db.OpenReader(dbPath, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rd.Close() })
	c := &clock{t: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)}
	a := auth.New(d, c.now)
	a.SetReader(rd)
	// Resolved, so path checks behave the same where the temp dir is a
	// symlink (macOS: /var -> /private/var).
	media, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	certExp := c.now().Add(60 * 24 * time.Hour)
	e := &env{t: t, db: d, auth: a, clock: c,
		player: &fakePlayer{dir: t.TempDir(), sessions: map[string]*fakeStream{}},
		connect: &fakeConnect{auth: a, now: c.now, db: d, rd: rd, claimErr: errors.New("not expected"),
			status: connect.ConnectStatus{Registered: true, Address: "192.168.1.10:8443", CertificateExpiresAt: &certExp}},
		scanner: &fakeScanner{}, matcher: &fakeMatcher{},
		media: media, images: t.TempDir(),
	}
	cfg := Config{
		DB: d, ReadDB: rd, Auth: a, Player: e.player, Connect: e.connect, Scanner: e.scanner, Matcher: e.matcher,
		Images:   images.New(e.images),
		Hardware: hw.Hardware{Kind: "cpu", H264: true},
		RetestHardware: func(ctx context.Context) hw.Hardware {
			return hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true, HEVC: true}
		},
		Subtitles: func(ctx context.Context, path string, index int, w io.Writer) error {
			e.subMu.Lock()
			e.subs = append(e.subs, index)
			hook := e.subHook
			e.subMu.Unlock()
			if hook != nil {
				return hook(ctx, path, index, w)
			}
			_, err := io.WriteString(w, "WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n")
			return err
		},
		SubtitleDir: filepath.Join(t.TempDir(), "subs"),
		MediaDir:    e.media, Version: "1.2.3", BuiltinTMDBKey: "builtin", Now: c.now,
		Port: 8098,
	}
	for _, o := range opts {
		o(&cfg)
	}
	e.cfg = cfg
	e.api = New(cfg)
	t.Cleanup(e.api.Wait) // before the temporary folders are removed
	e.h = e.api.Handler()
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, filepath.Join(e.media, "movies"))
	if err != nil {
		t.Fatal(err)
	}
	e.lib, _ = r.LastInsertId()
	if _, err := d.Exec(`INSERT INTO household_libraries(household_id, library_id) SELECT id, ? FROM households`, e.lib); err != nil {
		t.Fatal(err)
	}
	return e
}

// internetOn turns internet access on with an external port (the setting
// the fake Connect reads), so clients with a public address reach the TV
// port (internetGate).
func (e *env) internetOn(port int) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_port', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, port); err != nil {
		e.t.Fatal(err)
	}
}

type reqOpt func(*http.Request)

func withBearer(tok string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}
func withCookie(c *http.Cookie) reqOpt { return func(r *http.Request) { r.AddCookie(c) } }
func withRemote(addr string) reqOpt    { return func(r *http.Request) { r.RemoteAddr = addr } }
func withHeader(k, v string) reqOpt    { return func(r *http.Request) { r.Header.Set(k, v) } }
func withContext(ctx context.Context) reqOpt {
	return func(r *http.Request) { *r = *r.WithContext(ctx) }
}

func (p *fakePlayer) getCount(id string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, g := range p.gets {
		if g == id {
			n++
		}
	}
	return n
}

func (p *fakePlayer) startCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func (e *env) do(h http.Handler, method, path string, body any, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "192.168.1.50:40000"
	// With Connect the Connect name, where the web app is used.
	r.Host = "192.168.1.10:8096"
	if e.cfg.Connect != nil {
		r.Host = "abc.yomi.direct:8098"
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	// A browser sends its origin with every change: the request's own,
	// unless a test sets another one (withOrigin, withoutOrigin).
	if _, set := r.Header["Origin"]; !set && r.Method != http.MethodGet && r.Method != http.MethodHead {
		o, _ := e.api.requestOrigin(r)
		r.Header.Set("Origin", o)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// adminDo makes an admin request as the server administrator of the setup
// (its user cookie, and JSON type).
func (e *env) adminDo(method, path string, body any, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	if e.adminCookie == nil {
		e.setupAdmin()
	}
	opts = append([]reqOpt{withUserCookie(e.adminCookie), withHeader("Content-Type", "application/json")}, opts...)
	return e.do(e.h, method, "/admin/api/v1"+path, body, opts...)
}

// withUserCookie sends c's session under both user cookie names, so it
// counts on plain http (yomi_user) and on a secure origin
// (__Host-yomi_user) alike; the server reads only the name of the
// request's own origin.
func withUserCookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: c.Value})
		r.AddCookie(&http.Cookie{Name: auth.SecureUserCookie, Value: c.Value})
	}
}

// setupAdmin creates the first server administrator, the user "admin"
// with password "secret-password", and keeps its user cookie for adminDo.
// The profile the setup creates is removed again, so tests start without
// profiles (TestSetupCreatesProfile covers it).
func (e *env) setupAdmin() {
	e.t.Helper()
	w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"))
	if w.Code != http.StatusCreated {
		e.t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if _, err := e.db.Exec(`DELETE FROM profiles WHERE name = 'admin'`); err != nil {
		e.t.Fatal(err)
	}
	e.adminCookie = cookieFrom(e.t, w)
}

func setupBody(password string) map[string]string {
	return map[string]string{"serverName": "Yomi", "username": "admin", "password": password}
}

func loginBody(username, password string) map[string]any {
	return map[string]any{"username": username, "password": password}
}

// login signs in at POST /api/v1/web/login (the one sign-in, also for
// server administrators) from its own address (so the per-IP limit does
// not get in the way) and returns the response.
func (e *env) login(username, password string, stay bool, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	e.loginN++
	body := map[string]any{"username": username, "password": password, "staySignedIn": stay}
	opts = append([]reqOpt{withRemote("192.168.2." + strconv.Itoa(e.loginN%250+1) + ":1")}, opts...)
	return e.do(e.h, "POST", "/api/v1/web/login", body, opts...)
}

// loginCookie signs in and returns the cookie; the sign-in must succeed.
func (e *env) loginCookie(username, password string, stay bool, opts ...reqOpt) *http.Cookie {
	e.t.Helper()
	w := e.login(username, password, stay, opts...)
	wantStatus(e.t, w, http.StatusOK)
	return cookieFrom(e.t, w)
}

// as makes an admin API request with the session of user cookie c (under
// both names, see withUserCookie; and JSON type).
func (e *env) as(c *http.Cookie, method, path string, body any, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	opts = append([]reqOpt{withUserCookie(c), withHeader("Content-Type", "application/json")}, opts...)
	return e.do(e.h, method, "/admin/api/v1"+path, body, opts...)
}

// cookieFrom returns the user cookie w sets (userCookieFrom).
func cookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	return userCookieFrom(t, w)
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("read JSON: %v (%s)", err, w.Body)
	}
	return v
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status = %d, want %d (%s)", w.Code, code, strings.TrimSpace(w.Body.String()))
	}
}

// wantError checks that w is an API error with the given code and a
// non-empty English message, and returns the message.
func wantError(t *testing.T, w *httptest.ResponseRecorder, code string) string {
	t.Helper()
	m := decodeBody[map[string]string](t, w)
	if m["code"] != code || m["error"] == "" {
		t.Fatalf("error body = %s, want code %q with a message", strings.TrimSpace(w.Body.String()), code)
	}
	return m["error"]
}

// pair pairs a TV via a local code and the admin API and returns the device token.
func (e *env) pair(name string) string {
	e.t.Helper()
	w := e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": name}, withRemote("10.9.9.9:1"))
	wantStatus(e.t, w, 200)
	code := decodeBody[map[string]string](e.t, w)["code"]
	wantStatus(e.t, e.adminDo("POST", "/devices/claim", map[string]string{"code": code}), 200)
	w = e.do(e.h, "POST", "/api/v1/devices/exchange", map[string]string{"code": code, "deviceName": name}, withRemote("10.9.9.9:1"))
	wantStatus(e.t, w, 200)
	return decodeBody[map[string]string](e.t, w)["deviceToken"]
}

func (e *env) profile(name string) int64 {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO profiles(name) VALUES(?)`, name)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func (e *env) selectProfile(deviceTok string, profileID int64) string {
	e.t.Helper()
	w := e.do(e.h, "POST", "/api/v1/profiles/"+itoa(profileID)+"/select", map[string]string{}, withBearer(deviceTok))
	wantStatus(e.t, w, 200)
	return decodeBody[map[string]string](e.t, w)["sessionToken"]
}

// tvSession pairs a TV, creates a profile and returns the session token.
func (e *env) tvSession() (deviceTok, sessionTok string, profileID int64) {
	e.t.Helper()
	deviceTok = e.pair("Living room")
	profileID = e.profile("Anna")
	return deviceTok, e.selectProfile(deviceTok, profileID), profileID
}

func (e *env) movie(title, probe, problem string) (itemID, fileID int64) {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, ?, lower(?), 1)`, e.lib, title, title)
	if err != nil {
		e.t.Fatal(err)
	}
	itemID, _ = r.LastInsertId()
	langs, width := subs.ProbeColumns(probe)
	r, err = e.db.Exec(`INSERT INTO files(item_id, path, probe_json, problem, sub_langs, video_width) VALUES(?, ?, ?, ?, ?, ?)`,
		itemID, "/media/movies/"+title+".mkv", probe, problem, langs, width)
	if err != nil {
		e.t.Fatal(err)
	}
	fileID, _ = r.LastInsertId()
	return itemID, fileID
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (e *env) subCalls() int {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	return len(e.subs)
}

// eventually waits until cond is true (max 5 s).
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *fakePlayer) SetMaxTranscodes(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.max = n
}

func (p *fakePlayer) maxSet() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.max
}
