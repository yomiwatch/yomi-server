// Package httpapi holds the HTTP handlers: the TV API (https, /api/v1/...,
// with CORS and Private Network Access) and the admin API
// (/admin/api/v1/..., only with the user cookie of a server administrator). Errors from both
// have the shape {"error": "<English message>", "code": "<code>"}; the
// codes are in package apierr.
package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/segments"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
	"github.com/yomiwatch/yomi-server/internal/trackpref"
	"github.com/yomiwatch/yomi-server/internal/trailerrelay"
	"github.com/yomiwatch/yomi-server/internal/updates"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// Player starts and manages HLS sessions; NewManagerPlayer in production.
type Player interface {
	Start(ctx context.Context, path string, d play.Decision, startS float64, h hw.Hardware) (Stream, error)
	Get(id string) (Stream, bool)
	// Alive reports whether a session still exists and is not idle beyond
	// its timeout, without marking it as used (unlike Get).
	Alive(id string) bool
	// Running reports whether a session exists and its ffmpeg still runs
	// (it holds a transcode slot), without marking it as used.
	Running(id string) bool
	Stop(id string)
	// SetMaxTranscodes changes the concurrent video transcode limit at runtime.
	SetMaxTranscodes(n int)
}

// Stream is one HLS session of a Player.
type Stream interface {
	SessionID() string
	Path(name string) (string, bool)
	// WaitReady waits for the playlist. It returns ctx.Err() when ctx ends
	// first (ffmpeg may still be working) and another error when ffmpeg
	// exited before the playlist was there.
	WaitReady(ctx context.Context) error
}

// Connect is the part of connect.Service the API uses. May be nil.
type Connect interface {
	Claim(ctx context.Context, code string, t auth.PairingTarget) error
	TMDBKey() string
	Hostname() string
	ID() string
	Status() connect.ConnectStatus
	// LANHostname is lan.<hostname> once Connect gave the LAN name, else "".
	LANHostname() string
	// Internet is the state of internet access.
	Internet() connect.InternetStatus
	// Proof answers Yomi Connect's check of the public address: the
	// signature with the registered key over the server id and nonce.
	// Errors: connect.ErrNotRegistered, or an invalid nonce.
	Proof(nonce string) (string, error)
	// SetInternetPort turns internet access on with an external port, or
	// off with 0.
	SetInternetPort(ctx context.Context, port int) error
	// CheckReachability checks port from the internet and through the
	// server's own public address. Errors: connect.ErrNotRegistered,
	// connect.ErrTooMany, connect.ErrUnavailable.
	CheckReachability(ctx context.Context, port int) (connect.Reachability, error)
}

// AddressApplier starts or stops Yomi Connect for an
// address mode ("unset", "connect" or "custom" with customURL).
type AddressApplier interface {
	ApplyAddress(mode, customURL string) error
}

// Address modes (setting address_mode).
const (
	AddressUnset   = "unset"
	AddressConnect = "connect"
	AddressCustom  = "custom"
)

// address is the address in effect: the mode, and with custom the URL
// (empty when the stored one was rejected) and where it came from.
type address struct {
	mode, customURL, source string
}

// active reports whether the TVs have an address: Connect, or a usable
// custom URL.
func (ad address) active() bool {
	return ad.mode == AddressConnect || (ad.mode == AddressCustom && ad.customURL != "")
}

// freeSpaceChecker is implemented by a Player that can tell whether its
// transcode folder has enough free space (NewManagerPlayer).
type freeSpaceChecker interface {
	FreeSpaceOK() bool
}

// Scanner scans libraries (scan.Scanner).
type Scanner interface {
	ScanLibrary(ctx context.Context, libraryID int64) (scan.Result, error)
	// ScanTitle scans the folders of one movie or series; scan.ErrBusy
	// while a library is being scanned, scan.ErrNotTitle for other items.
	ScanTitle(ctx context.Context, itemID int64) (scan.Result, error)
	// SetEpisodeNumber and ClearEpisodeNumber set or clear the number of
	// an episode by hand and return the series and episode that now hold
	// its files; scan.ErrBusy during a scan, scan.ErrNotEpisode for other
	// items.
	SetEpisodeNumber(ctx context.Context, episodeID int64, season, episode int) (seriesID, newEpisodeID int64, err error)
	ClearEpisodeNumber(ctx context.Context, episodeID int64) (seriesID, newEpisodeID int64, err error)
	Progress() map[int64]scan.Progress
}

// Matcher matches items to TMDB (tmdb.Matcher).
type Matcher interface {
	EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error)
	Assign(ctx context.Context, itemID, tmdbID int64) error
	BackfillRatings(ctx context.Context, limit int) (int, error)
	// RefetchRatings looks up the ratings of the matched titles of retry
	// and after id after again (after the rating country changed), calling
	// save with the resume point and the failed items.
	RefetchRatings(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error)
	// RefetchProgress reports the current (or last) RefetchRatings run.
	RefetchProgress() (done, total int, running bool)
	// RefetchMetadata fetches the texts of the matched titles of retry and
	// after id after again (after the metadata language changed), calling
	// save with the resume point and the failed items.
	RefetchMetadata(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error) (int, error)
	// MetadataRefetchProgress reports the current (or last)
	// RefetchMetadata run.
	MetadataRefetchProgress() (done, total int, running bool)
	// Progress reports the current (or last) EnrichPending run.
	Progress() (done, total int, running bool)
}

// Searcher searches TMDB by title (tmdb.Client).
type Searcher interface {
	SearchMovie(ctx context.Context, title string, year int) ([]tmdb.Result, error)
	SearchTV(ctx context.Context, title string, year int) ([]tmdb.Result, error)
	ImageURL(size, path string) string
}

// Trailers are what YouTube trailers need: the trailer's key from TMDB,
// YouTube's stream for it and the relay that passes it on.
type Trailers struct {
	// Key returns the YouTube key of a movie's ("movie") or series'
	// ("series") best trailer, "" for none (tmdb.Client.TrailerKey).
	Key func(ctx context.Context, kind string, tmdbID int64) (string, error)
	// HLS returns YouTube's HLS master playlist URL (youtube.Reader).
	HLS func(ctx context.Context, key string) (string, error)
	// Relay passes the stream on under /api/v1/trailers/relay/.
	Relay *trailerrelay.Relay
}

// ImageStore serves stored images (images.Store).
type ImageStore interface {
	Path(key string) (string, bool)
	// Variant returns the resized WebP version of key for width (that
	// width or the nearest larger); false: none, serve the original.
	Variant(key string, width int) (string, bool)
}

// StartProbe looks up start positions with ffprobe (probe.SourceKeyframe
// and probe.OutputKeyframe).
type StartProbe interface {
	// SourceKeyframe returns the title time of the keyframe a remux that
	// seeks to t starts its video with.
	SourceKeyframe(ctx context.Context, path string, t float64) (float64, error)
	// OutputKeyframe returns the stream time of the first video keyframe
	// of a session's first segment.
	OutputKeyframe(ctx context.Context, initPath, segPath string) (float64, error)
}

// SubtitleFunc writes subtitle track index of path as WebVTT to w.
type SubtitleFunc func(ctx context.Context, path string, index int, w io.Writer) error

// Config holds the API's dependencies.
type Config struct {
	DB *sql.DB // the single writer (db.Open); also reads without ReadDB
	// ReadDB holds read-only connections (db.OpenReader), so the admin
	// pages and the TV catalogue never wait behind a write; nil: DB.
	ReadDB *sql.DB
	// OnLibrariesChanged, when set, is called after a library is created,
	// updated or deleted (the folder watcher reloads its folders).
	OnLibrariesChanged func()
	Users              *users.Store // nil: a new store on DB
	Auth               *auth.Service
	Player             Player
	Connect            Connect // nil: no Yomi Connect
	Scanner            Scanner
	Matcher            Matcher
	Search             Searcher // nil: title search answers tmdb_no_key
	// Trailers plays TMDB's YouTube trailers through the server; nil: only
	// trailer files.
	Trailers *Trailers
	Images   ImageStore
	// StartProbe finds where a remuxed stream really starts (for
	// actualStartSeconds). nil: POST /play reports the requested start.
	StartProbe StartProbe
	Events     *events.Log // nil: a new log on DB
	// WebURL gives the https base address of the TV API, which the links
	// to users (invitations, password links) start with: the custom URL,
	// or https://<Connect hostname>:<port>, where port is the external
	// port while internet access is active and the port otherwise
	// (left out when 443). "" while no address is chosen. nil: always "". It is a func so an address change is seen.
	WebURL func() string
	// LANURL gives the address of the TV API on the local network:
	// https://lan.<Connect hostname>:<port>, "" when Connect gave no
	// LAN name (or with a custom URL). nil: always "".
	LANURL func() string
	// Port is the one port of the admin screen, the web app and the TV API.
	Port int

	Hardware       hw.Hardware
	RetestHardware func(ctx context.Context) hw.Hardware // "Test hardware again"
	Subtitles      SubtitleFunc                          // default ffmpeg
	// SubtitleService is the subtitle worker; nil: not configured, and the
	// subtitle endpoints answer 409 subtitles_off.
	SubtitleService SubtitleService
	// PictureText is the picture text worker, for its progress in GET
	// /subtitles/status; nil: the counts are 0.
	PictureText PictureTextStatus
	// SegmentService is the segment worker; nil: GET /segments/status
	// answers 409 segments_off and opening an item queues nothing.
	SegmentService segsettings.Service
	// AudioAvailable: the server's ffmpeg has Chromaprint, so the audio
	// analysis source can be switched on.
	AudioAvailable bool
	// SubtitleProviders are all subtitle providers, the same ones the
	// subtitle worker uses (the admin lists and configures them).
	SubtitleProviders []subprovider.Provider
	// Providers are extra providers for the Providers page, after the TMDB
	// and subtitle providers the API builds itself.
	Providers      []providers.Entry
	SubtitleDir    string         // cache for WebVTT, e.g. <TranscodeDir>/subs
	AdminHosts     []string       // extra allowed Host names for the admin API
	TrustedProxies []netip.Prefix // reverse proxies whose X-Forwarded-For counts

	// HardwarePending: the first hardware test still runs; Hardware is
	// then the stored result of an earlier start (or zero) and /status
	// shows none. FirstHardware or a retest ends it.
	HardwarePending bool

	MaxTranscodesEnv int    // YOMI_MAX_TRANSCODES when set in the environment, else 0
	TranscodeDir     string // shown read-only in the settings
	MediaDir         string // libraries must be inside this folder
	CustomURL        string // custom URL at startup: TV API behind the user's own proxy
	CustomURLSource  string // where CustomURL came from: "env", "setting" or "" (none)
	// AddressMode is the address mode at startup: "unset", "connect" or
	// "custom". "" is the behaviour from before address modes: custom with
	// a CustomURL, otherwise connect (unset without Connect).
	AddressMode string
	// Address applies a changed address mode or custom URL right away
	// (nil: the change is only stored and reported).
	Address AddressApplier
	// CustomURLRejected is the custom_url setting that was rejected as
	// invalid at startup ("" if none was rejected).
	CustomURLRejected string
	// VPS is VPS mode (YOMI_HOSTING, or detected: a server on a public
	// address): "local" is loopback only, and internet access and the
	// admin screen from outside are fixed on.
	VPS            bool
	BuiltinTMDBKey string
	FFmpeg         string
	Version        string
	// Updates gives the last versions.json (nil: none, so no update banner
	// and no compatibility notice).
	Updates interface {
		Latest() (updates.Versions, bool)
	}
	Install string // YOMI_INSTALL: unraid, docker, synology or linux; shown in the status
	// Deprecated lists renamed environment variables in use; the status
	// shows them as a warning.
	Deprecated []DeprecatedEnv
	Now        func() time.Time
	Logger     *slog.Logger
	Context    context.Context // for background tasks (scans); default Background
}

// DeprecatedEnv is an environment variable in use under its old name.
type DeprecatedEnv struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// API serves the TV and admin APIs.
type API struct {
	cfg     Config
	db      *sql.DB // writes (and reads that must see them in a transaction)
	rd      *sql.DB // plain reads: cfg.ReadDB, or db
	auth    *auth.Service
	catalog *catalog.Catalog
	tracks  trackpref.Store
	now     func() time.Time
	log     *slog.Logger

	requestLimit      *limiter // POST /devices/request per IP
	setupLimit        *limiter // admin setup per IP
	userPasswordLimit *limiter // wrong current passwords per user (PUT /web/me/password)
	webLimit          *limiter // user login, accept and password-link per IP (/api/v1/web)
	proofLimit        *limiter // GET /connect-proof per IP
	claimLimit        *limiter // POST /web/devices/claim per user per minute
	claimFailLimit    *limiter // failed POST /web/devices/claim per user per hour
	users             *users.Store
	events            *events.Log
	subs              *subtitleCache

	// clientSeen (under clientMu) holds the client versions already logged.
	clientMu   sync.Mutex
	clientSeen map[string]bool

	mu       sync.Mutex
	hardware hw.Hardware
	plays    map[string]*playRecord
	// playLocks serialises POST /play per device.
	playLocks keyedLock
	// remoteMu serialises a remote start's budget, decision and
	// reservation (quality.go); remoteReserved (under remoteMu) holds what
	// remote starts still in progress use, per device.
	remoteMu       sync.Mutex
	remoteReserved map[int64]remoteHold
	// hardwarePending (under mu): the first hardware test still runs.
	// hwMu serialises storing a hardware result with using it.
	hardwarePending bool
	hwMu            sync.Mutex
	// addr (under mu) is the address in effect; addrMu serialises
	// changing it (applying can take a moment).
	addr   address
	addrMu sync.Mutex

	// internetAdmin is the admin switch (setting internet_admin): the admin
	// screen may be used from outside. Written under addrMu.
	internetAdmin atomic.Bool
	// setupToken is the one-time setup token of VPS mode (setup_token.go):
	// set while no administrator exists, nil otherwise.
	setupToken atomic.Pointer[string]
	// scans holds the stop function of every library being scanned now
	// (admin scans and loop scans); see claimScan.
	scans map[int64]context.CancelCauseFunc
	// matching holds the libraries whose admin scan is done and that wait
	// for the TMDB enrichment that follows it (phase "matching").
	matching map[int64]bool
	// counts and freeSpace cache what GET /status shows (see refreshed).
	counts    refreshed[catalog.Counts]
	freeSpace refreshed[bool]

	// ratingRefetch and metadataRefetch re-fetch the age ratings and the
	// texts of all matched titles after the rating country or the metadata
	// language changed.
	ratingRefetch, metadataRefetch *refetchJob

	// metaLang caches the metadata language ("" = not read yet); see
	// MetadataLanguage.
	metaLangMu sync.Mutex
	metaLang   string

	bg sync.WaitGroup
}

// New creates the API.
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
	if cfg.ReadDB == nil {
		cfg.ReadDB = cfg.DB
	}
	if cfg.Users == nil {
		cfg.Users = users.New(cfg.DB, cfg.Now)
		cfg.Users.SetReader(cfg.ReadDB)
	}
	if cfg.Events == nil {
		cfg.Events = events.New(cfg.DB, cfg.Now)
		cfg.Events.SetReader(cfg.ReadDB)
	}
	ad := address{mode: cfg.AddressMode}
	if ad.mode == "" {
		switch {
		case cfg.CustomURL != "":
			ad.mode = AddressCustom
		case cfg.Connect != nil:
			ad.mode = AddressConnect
		default:
			ad.mode = AddressUnset
		}
	}
	if ad.mode == AddressCustom {
		ad.customURL, ad.source = cfg.CustomURL, cfg.CustomURLSource
	}
	a := &API{
		cfg:               cfg,
		db:                cfg.DB,
		rd:                cfg.ReadDB,
		auth:              cfg.Auth,
		catalog:           catalog.New(cfg.DB, cfg.Now),
		tracks:            trackpref.Store{DB: cfg.DB, RD: cfg.ReadDB, Now: cfg.Now},
		now:               cfg.Now,
		log:               cfg.Logger,
		requestLimit:      newLimiter(),
		setupLimit:        newLimiter(),
		userPasswordLimit: newLimiter(),
		webLimit:          newLimiter(),
		proofLimit:        newLimiter(),
		claimLimit:        newLimiter(),
		claimFailLimit:    newWindowLimiter(time.Hour),
		users:             cfg.Users,
		events:            cfg.Events,
		subs:              newSubtitleCache(cfg.SubtitleDir, cfg.Subtitles),
		hardware:          cfg.Hardware,
		plays:             map[string]*playRecord{},
		scans:             map[int64]context.CancelCauseFunc{},
		matching:          map[int64]bool{},
	}
	a.catalog.SetReader(cfg.ReadDB)
	if cfg.Auth != nil {
		cfg.Auth.SetCookieLookup(a.cookieDevice)
		cfg.Auth.SetUserBearerLookup(a.appDevice)
		cfg.Auth.SetCookieName(a.userCookieName)
		cfg.Auth.SetBrowserEnd(a.deleteBrowserDevice)
	}
	a.hardwarePending, a.addr = cfg.HardwarePending, ad
	a.internetAdmin.Store(a.setting(context.Background(), internetAdminKey) == "1")
	a.initSetupToken(context.Background())
	a.ratingRefetch = newRatingRefetch(a)
	a.metadataRefetch = newMetadataRefetch(a)
	a.catalog.MetadataLanguage = a.metadataLanguage
	a.storeProvidersAdded(context.Background())
	a.catalog.SetSegmentSources(func(ctx context.Context) []segments.Source {
		return segsettings.Sources(providers.Getter(a.subGetter(ctx)), a.providerEntries())
	})
	return a
}

// Wait waits until background tasks (scans) are done.
func (a *API) Wait() { a.bg.Wait() }

// TMDBKey returns the key for enrichment: the user's own key from the
// settings, otherwise the one from Yomi Connect, otherwise the built-in one.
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

// FirstHardware stores and uses the result of the hardware test at
// startup (and ends HardwarePending), unless a retest already ended it;
// it reports whether h was used. Storing failures are logged.
func (a *API) FirstHardware(ctx context.Context, h hw.Hardware) bool {
	a.hwMu.Lock()
	defer a.hwMu.Unlock()
	a.mu.Lock()
	pending := a.hardwarePending
	a.mu.Unlock()
	if !pending {
		return false
	}
	if err := hw.Save(ctx, a.db, h); err != nil {
		a.log.Warn("storing hardware failed", "err", err)
	}
	a.mu.Lock()
	a.hardware, a.hardwarePending = h, false
	a.mu.Unlock()
	return true
}

func (a *API) address() address {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.addr
}

// CustomURL returns the custom URL in effect ("" when the address mode is
// not custom, or the stored URL was rejected).
func (a *API) CustomURL() string { return a.address().customURL }

// Hardware is the current hardware test result (for the background
// workers that decode on the GPU).
func (a *API) Hardware() hw.Hardware { return a.currentHardware() }

func (a *API) currentHardware() hw.Hardware {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hardware
}

func (a *API) setting(ctx context.Context, key string) string {
	var v string
	if err := a.rd.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return ""
	}
	return v
}

func (a *API) setSetting(ctx context.Context, key, value string) error {
	_, err := a.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// remoteIP is the direct connection address.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientKey is the key a client's attempts are limited under: its IPv4
// address, or the /64 network of an IPv6 address (one device or network
// can pick any address in its /64, so per address would not limit it).
func clientKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is6() || a.Is4In6() {
		return ip
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// adminClientIP is the admin client's address: the connection address,
// unless that is a trusted proxy (TrustedProxies); then the address its
// X-Forwarded-For names.
func (a *API) adminClientIP(r *http.Request) string {
	peer := remoteIP(r)
	if ip, ok := a.forwardedFor(r, peer); ok {
		return ip
	}
	return peer
}

func (a *API) trustedProxy(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range a.cfg.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// forwardedFor returns the client address from X-Forwarded-For when peer is
// a trusted proxy. The list is read from the right: each proxy appends the
// address it got the request from, so the rightmost entry that is not
// itself a trusted proxy is the client. Entries left of it can be made up
// by the client and never count. ok is false when peer is not trusted or
// the header holds no usable address.
func (a *API) forwardedFor(r *http.Request, peer string) (string, bool) {
	p, err := netip.ParseAddr(peer)
	if err != nil || len(a.cfg.TrustedProxies) == 0 || !a.trustedProxy(p) {
		return "", false
	}
	var parts []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		parts = append(parts, strings.Split(v, ",")...)
	}
	last := ""
	for i := len(parts) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			// Garbage from a client: stop at the last proxy-set address.
			break
		}
		last = ip.Unmap().String()
		if !a.trustedProxy(ip) {
			return last, true
		}
	}
	// Only proxies (or nothing usable): the leftmost trusted entry, if any.
	return last, last != ""
}

func privatePeer(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

// tvClientIP returns the TV's address. Only if a custom URL is in effect,
// so the TV API runs behind the user's own proxy, and the connection comes
// from the local network (that proxy), does X-Forwarded-For count, and
// then only its last element: our proxy set that; earlier elements can be
// made up by the client. The custom URL in effect is YOMI_CUSTOM_URL, or
// the custom_url setting while the address mode is custom.
func (a *API) tvClientIP(r *http.Request) string {
	peer := remoteIP(r)
	if ip, ok := a.forwardedFor(r, peer); ok {
		return ip
	}
	if a.address().customURL == "" || !privatePeer(peer) {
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

// writeError writes {"error": msg, "code": code}; code is one of the
// apierr.Code* constants.
func writeError(w http.ResponseWriter, status int, code, msg string) {
	apierr.Write(w, status, code, msg)
}

func (a *API) internal(w http.ResponseWriter, err error) {
	a.log.Error("internal error", "err", err)
	writeError(w, http.StatusInternalServerError, apierr.CodeInternal, "internal error")
}

const maxBody = 1 << 20

// decode reads a JSON body. An empty body gives the zero value.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidJSON, "invalid JSON in the request")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
		return 0, false
	}
	return id, true
}

// maxLimiterEntries caps the number of keys per limiter.
const maxLimiterEntries = 4096

// limiter counts attempts per key in fixed windows (one minute unless
// made with newWindowLimiter).
type limiter struct {
	mu     sync.Mutex
	m      map[string]limitWindow
	window time.Duration
}

type limitWindow struct {
	start time.Time
	n     int
}

func newLimiter() *limiter { return newWindowLimiter(time.Minute) }

func newWindowLimiter(window time.Duration) *limiter {
	return &limiter{m: map[string]limitWindow{}, window: window}
}

// refund takes back one attempt counted by hit in key's current window
// (for an attempt that turned out not to count, such as a right password).
func (l *limiter) refund(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w, ok := l.m[key]; ok && now.Sub(w.start) < l.window && w.n > 0 {
		w.n--
		l.m[key] = w
	}
}

func (l *limiter) hit(key string, limit int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, known := l.m[key]; !known && len(l.m) >= maxLimiterEntries {
		for k, w := range l.m {
			if now.Sub(w.start) >= l.window {
				delete(l.m, k)
			}
		}
		// Still full (many addresses within a minute): drop arbitrary keys
		// down to 3/4, so memory stays bounded and not every new key walks
		// the whole map again.
		for k := range l.m {
			if len(l.m) <= maxLimiterEntries*3/4 {
				break
			}
			delete(l.m, k)
		}
	}
	w := l.m[key]
	if now.Sub(w.start) >= l.window {
		w = limitWindow{start: now}
	}
	w.n++
	l.m[key] = w
	return w.n <= limit
}

// ffmpegSubtitles converts a text subtitle track to WebVTT. ffmpeg may only
// read local files, and a subtitle file gets the demuxer of its extension:
// its text can come from a subtitle provider, and must not make ffmpeg
// read it as a playlist or anything else.
func ffmpegSubtitles(ffmpeg string) SubtitleFunc {
	return func(ctx context.Context, path string, index int, w io.Writer) error {
		ext := strings.ToLower(filepath.Ext(path))
		external := subs.IsSubtitleExt(ext)
		args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "file"}
		if external {
			args = append(args, "-f", subs.FFmpegFormat(ext))
			// Subtitle files come in any encoding; ffmpeg assumes UTF-8.
			raw, err := subs.ReadFile(path)
			if err != nil {
				return err
			}
			dir, err := os.MkdirTemp("", "yomi-sub-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			path = filepath.Join(dir, "in"+ext)
			if err := os.WriteFile(path, subs.ToUTF8(raw), 0o600); err != nil {
				return err
			}
		}
		args = append(args, "-i", path, "-map", "0:"+strconv.Itoa(index), "-f", "webvtt", "-")
		cmd := exec.CommandContext(ctx, ffmpeg, args...)
		if !external {
			cmd.Stdout = w
			return cmd.Run()
		}
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return err
		}
		if !bytes.Contains(out.Bytes(), []byte("-->")) {
			return errors.New("subtitle file has no cues")
		}
		_, err := w.Write(out.Bytes())
		return err
	}
}

// NewManagerPlayer turns a play.Manager into a Player.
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

func (p managerPlayer) Alive(id string) bool { return p.m.Alive(id) }

func (p managerPlayer) Running(id string) bool { return p.m.Running(id) }

func (p managerPlayer) Stop(id string) { p.m.Stop(id) }

func (p managerPlayer) SetMaxTranscodes(n int) { p.m.SetMaxTranscodes(n) }

func (p managerPlayer) FreeSpaceOK() bool { return p.m.FreeSpaceOK() }
