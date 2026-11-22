// Package httpapi bevat de HTTP-handlers: de tv-API (https, /api/v1/...,
// met CORS en Private Network Access) en de beheer-API (http,
// /admin/api/v1/..., alleen met de eigen sessiecookie).
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/catalog"
	"github.com/flowan/yomi-server/internal/hw"
	"github.com/flowan/yomi-server/internal/play"
	"github.com/flowan/yomi-server/internal/scan"
	"github.com/flowan/yomi-server/internal/tmdb"
)

// Player start en beheert HLS-sessies; in productie NewManagerPlayer.
type Player interface {
	Start(ctx context.Context, path string, d play.Decision, startS float64, h hw.Hardware) (Stream, error)
	Get(id string) (Stream, bool)
	Stop(id string)
}

// Stream is één HLS-sessie van een Player.
type Stream interface {
	SessionID() string
	Path(name string) (string, bool)
	WaitReady(ctx context.Context) error
}

// Connect is het deel van connect.Service dat de API gebruikt. Mag nil zijn.
type Connect interface {
	Claim(ctx context.Context, code string) error
	TMDBKey() string
	Hostname() string
	ID() string
}

// Scanner scant bibliotheken (scan.Scanner).
type Scanner interface {
	ScanLibrary(ctx context.Context, libraryID int64) (scan.Result, error)
	Progress() map[int64]float64
}

// Matcher koppelt items aan TMDB (tmdb.Matcher).
type Matcher interface {
	EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error)
	Assign(ctx context.Context, itemID, tmdbID int64) error
}

// ImageStore levert opgeslagen afbeeldingen (images.Store).
type ImageStore interface {
	Path(key string) (string, bool)
}

// SubtitleFunc schrijft ondertitelspoor index van path als WebVTT naar w.
type SubtitleFunc func(ctx context.Context, path string, index int, w io.Writer) error

// Config bevat de afhankelijkheden van de API.
type Config struct {
	DB      *sql.DB
	Auth    *auth.Service
	Player  Player
	Connect Connect // nil: geen Yomi Connect
	Scanner Scanner
	Matcher Matcher
	Images  ImageStore

	Hardware       hw.Hardware
	RetestHardware func(ctx context.Context) hw.Hardware // "Hardware opnieuw testen"
	Subtitles      SubtitleFunc                          // standaard ffmpeg
	SubtitleDir    string                                // cache voor WebVTT, bijv. <TranscodeDir>/subs
	AdminHosts     []string                              // extra toegestane Host-namen voor de beheer-API

	MediaDir       string // bibliotheken moeten hierbinnen liggen
	CustomURL      string // eigen adres bij het opstarten: tv-API achter de eigen proxy
	BuiltinTMDBKey string
	FFmpeg         string
	Version        string
	Now            func() time.Time
	Logger         *slog.Logger
	Context        context.Context // voor achtergrondtaken (scans); standaard Background
}

// API bedient de tv- en beheer-API.
type API struct {
	cfg     Config
	db      *sql.DB
	auth    *auth.Service
	catalog *catalog.Catalog
	now     func() time.Time
	log     *slog.Logger

	requestLimit *limiter // POST /devices/request per IP
	loginLimit   *limiter // admin-login per IP
	setupLimit   *limiter // admin-setup per IP
	subs         *subtitleCache

	mu       sync.Mutex
	hardware hw.Hardware
	plays    map[string]*playRecord
	scanning map[int64]bool

	admin adminSessions
	bg    sync.WaitGroup
}

// New maakt de API.
func New(cfg Config) *API {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if cfg.Subtitles == nil {
		cfg.Subtitles = ffmpegSubtitles(cfg.FFmpeg)
	}
	return &API{
		cfg:          cfg,
		db:           cfg.DB,
		auth:         cfg.Auth,
		catalog:      catalog.New(cfg.DB, cfg.Now),
		now:          cfg.Now,
		log:          cfg.Logger,
		requestLimit: newLimiter(),
		loginLimit:   newLimiter(),
		setupLimit:   newLimiter(),
		subs:         newSubtitleCache(cfg.SubtitleDir, cfg.Subtitles),
		hardware:     cfg.Hardware,
		plays:        map[string]*playRecord{},
		scanning:     map[int64]bool{},
		admin:        adminSessions{m: map[string]time.Time{}},
	}
}

// Wait wacht tot achtergrondtaken (scans) klaar zijn.
func (a *API) Wait() { a.bg.Wait() }

// TMDBKey geeft de sleutel voor verrijking: de eigen sleutel uit de
// instellingen, anders die van Yomi Connect, anders de ingebouwde.
func (a *API) TMDBKey() string {
	if k := a.setting(context.Background(), "tmdb_key"); k != "" {
		return k
	}
	if a.cfg.Connect != nil {
		if k := a.cfg.Connect.TMDBKey(); k != "" {
			return k
		}
	}
	return a.cfg.BuiltinTMDBKey
}

func (a *API) currentHardware() hw.Hardware {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hardware
}

func (a *API) setting(ctx context.Context, key string) string {
	var v string
	if err := a.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return ""
	}
	return v
}

func (a *API) setSetting(ctx context.Context, key, value string) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// remoteIP is het directe verbindingsadres. De beheer-API gebruikt alleen
// dit: X-Forwarded-For telt daar nooit.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func privatePeer(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

// tvClientIP geeft het adres van de tv. Alleen als bij het opstarten een
// eigen adres (CustomURL) is ingesteld, de tv-API dan achter de eigen proxy
// draait, en de verbinding uit het lokale netwerk komt (die proxy), telt
// X-Forwarded-For, en dan alleen het laatste element: dat zette onze proxy;
// eerdere elementen kan de client verzinnen. CustomURL is het eigen adres
// zoals main het bij het opstarten bepaalde (YOMI_CUSTOM_URL, anders de
// instelling custom_url); een latere wijziging telt pas na een herstart.
func (a *API) tvClientIP(r *http.Request) string {
	peer := remoteIP(r)
	if a.cfg.CustomURL == "" || !privatePeer(peer) {
		return peer
	}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(xff[len(xff)-1], ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return ip.String()
		}
	}
	return peer
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"fout": msg})
}

func (a *API) internal(w http.ResponseWriter, err error) {
	a.log.Error("interne fout", "err", err)
	writeError(w, http.StatusInternalServerError, "interne fout")
}

const maxBody = 1 << 20

// decode leest een JSON-body. Een lege body geeft de nulwaarde.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "ongeldige JSON in het verzoek")
		return false
	}
	return true
}

func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "niet gevonden")
		return 0, false
	}
	return id, true
}

// maxLimiterEntries begrenst het aantal sleutels per limiter.
const maxLimiterEntries = 4096

// limiter telt pogingen per sleutel in vaste vensters van een minuut.
type limiter struct {
	mu sync.Mutex
	m  map[string]limitWindow
}

type limitWindow struct {
	start time.Time
	n     int
}

func newLimiter() *limiter { return &limiter{m: map[string]limitWindow{}} }

func (l *limiter) hit(key string, limit int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, known := l.m[key]; !known && len(l.m) >= maxLimiterEntries {
		for k, w := range l.m {
			if now.Sub(w.start) >= time.Minute {
				delete(l.m, k)
			}
		}
		// Nog steeds vol (veel adressen binnen een minuut): willekeurige
		// sleutels laten vallen tot 3/4, zodat het geheugen begrensd blijft
		// en niet elke nieuwe sleutel de hele kaart opnieuw doorloopt.
		for k := range l.m {
			if len(l.m) <= maxLimiterEntries*3/4 {
				break
			}
			delete(l.m, k)
		}
	}
	w := l.m[key]
	if now.Sub(w.start) >= time.Minute {
		w = limitWindow{start: now}
	}
	w.n++
	l.m[key] = w
	return w.n <= limit
}

// ffmpegSubtitles zet een tekstondertitelspoor om naar WebVTT.
func ffmpegSubtitles(ffmpeg string) SubtitleFunc {
	return func(ctx context.Context, path string, index int, w io.Writer) error {
		cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path,
			"-map", "0:"+strconv.Itoa(index), "-f", "webvtt", "-")
		cmd.Stdout = w
		return cmd.Run()
	}
}

// NewManagerPlayer maakt van een play.Manager een Player.
func NewManagerPlayer(m *play.Manager) Player { return managerPlayer{m} }

type managerPlayer struct{ m *play.Manager }

type managedStream struct{ *play.Session }

func (s managedStream) SessionID() string { return s.ID }

func (p managerPlayer) Start(ctx context.Context, path string, d play.Decision, startS float64, h hw.Hardware) (Stream, error) {
	s, err := p.m.Start(ctx, path, d, startS, h)
	if err != nil {
		return nil, err
	}
	return managedStream{s}, nil
}

func (p managerPlayer) Get(id string) (Stream, bool) {
	s, ok := p.m.Get(id)
	if !ok {
		return nil, false
	}
	return managedStream{s}, true
}

func (p managerPlayer) Stop(id string) { p.m.Stop(id) }
