// Command yomi-server is Yomi's media server.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// Set at build time with -ldflags "-X main.version=... -X main.builtinTMDBKey=...".
var (
	version        = "dev"
	builtinTMDBKey = ""
)

const scanInterval = 15 * time.Minute

// readConns is the number of read-only database connections.
const readConns = 4

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runResetPassword(ctx, os.Args[2:], os.Getenv, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	check := flag.Bool("healthcheck", false, "check whether the admin API responds (for Docker HEALTHCHECK)")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	if *check {
		if err := healthcheck("http://127.0.0.1:" + strconv.Itoa(cfg.HTTPPort)); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(cfg, log); err != nil {
		var pe *portInUseError
		if errors.As(err, &pe) {
			log.Error(pe.Error(), "server", pe.Server, "port", pe.Port, "env", pe.Env)
		} else {
			log.Error("server stopped with an error", "err", err)
		}
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	if cfg.BuiltinTMDBKey == "" {
		cfg.BuiltinTMDBKey = builtinTMDBKey
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(cfg.ConfigDir, 0o700); err != nil {
		return fmt.Errorf("create config folder: %w", err)
	}
	dbPath := filepath.Join(cfg.ConfigDir, "yomi.db")
	database, err := db.Open(dbPath) // the single writer; migrates
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer database.Close()
	// Admin pages, the TV catalogue and token checks read here, so they
	// never wait behind a scan or enrichment writing.
	readDB, err := db.OpenReader(dbPath, readConns)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer readDB.Close()

	// Custom URL: YOMI_CUSTOM_URL, otherwise the setting.
	envURL := cfg.CustomURL
	var customURLSource, customURLRejected string
	if cfg.CustomURL, customURLSource, err = effectiveCustomURL(ctx, database, envURL); err != nil {
		log.Warn("custom URL ignored", "err", err)
		var inv *invalidCustomURLError
		if errors.As(err, &inv) {
			customURLRejected = inv.URL
		}
	}
	addressMode, err := resolveAddressMode(ctx, database, cfg.ConfigDir, envURL)
	if err != nil {
		return err
	}
	if addressMode != httpapi.AddressCustom { // a stored custom URL only counts in custom mode
		cfg.CustomURL, customURLSource = "", ""
	}
	log.Info("Yomi Server starting", "version", version, "configDir", cfg.ConfigDir, "mediaDir", cfg.MediaDir,
		"transcodeDir", cfg.TranscodeDir, "httpsPort", cfg.HTTPSPort, "httpPort", cfg.HTTPPort,
		"addressMode", addressMode, "customURL", cfg.CustomURL, "customURLFromEnv", envURL != "",
		"advertiseIP", cfg.AdvertiseIP, "builtinTMDBKey", cfg.BuiltinTMDBKey != "")

	// Empties the transcode folder; refuses a folder that is not ours.
	mgr, err := play.NewManager(play.ManagerConfig{Dir: cfg.TranscodeDir, FFmpeg: cfg.FFmpeg, MaxTranscodes: cfg.MaxTranscodes})
	if err != nil {
		return transcodeDirError(err)
	}
	// Precedence for the limit: stored setting > YOMI_MAX_TRANSCODES > 2.
	var storedMax string
	if err := database.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'max_transcodes'`).Scan(&storedMax); err == nil {
		if n, err := strconv.Atoi(storedMax); err == nil && n >= 1 && n <= 8 {
			mgr.SetMaxTranscodes(n)
		}
	}
	var bg sync.WaitGroup
	bg.Go(func() { mgr.Run(ctx) })

	authSvc := auth.New(database, time.Now)
	authSvc.SetReader(readDB)
	eventLog := events.New(database, time.Now)
	eventLog.SetReader(readDB)
	// Yomi Connect and the TV port run only once an address is set up, and
	// switch live when the admin changes it.
	addr := newAddressController(ctx, cfg, log, func(c config.Config) connectService {
		return connect.NewService(c, database, authSvc, connect.Options{Logger: log, Events: eventLog})
	})
	var storedKey string
	_ = database.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'connect_tmdb_key'`).Scan(&storedKey)
	addr.SetStoredKey(storedKey)
	addr.onConnect = func() {
		_, statErr := os.Stat("/.dockerenv")
		if ip, err := connect.DetectLANIP(); dockerBridgeWarning(statErr == nil, cfg.AdvertiseIP, "", ip, err) {
			log.Warn("the server probably runs in a Docker bridge network and finds no address the TV can reach; "+
				"choose network type Host or set YOMI_ADVERTISE_IP to the IP address of the Unraid server",
				"foundAddress", ip, "err", err)
		}
	}

	// Until the test below is done, playback uses the result of the last start.
	storedHW, _, err := hw.Load(ctx, database)
	if err != nil {
		log.Warn("reading the stored hardware failed", "err", err)
	}

	imgStore := images.New(filepath.Join(cfg.ConfigDir, "images"))
	// The TV gets resized WebP versions of the images; variantWorker makes them.
	imgStore.Resizer = images.FFmpeg{Path: cfg.FFmpeg}
	var api *httpapi.API // the key function is only called after New
	tmdbClient := tmdb.New(func() string { return api.TMDBKey() }, "", "")
	matcher := tmdb.NewMatcher(database, tmdbClient, imgStore)
	matcher.SetLogger(log)
	variantWorker := tmdb.NewVariantWorker(database, imgStore, log)
	matcher.OnImages(variantWorker.Nudge)
	scanner := scan.New(database, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		return probe.Run(ctx, cfg.FFprobe, path)
	}, time.Now)
	scanner.SetMediaDir(cfg.MediaDir)

	api = httpapi.New(httpapi.Config{
		DB: database, ReadDB: readDB, Auth: authSvc, Player: httpapi.NewManagerPlayer(mgr), Connect: addr, ConnectURL: cfg.ConnectURL,
		Scanner: scanner, Matcher: matcher, Search: tmdbClient, Images: imgStore, Events: eventLog,
		StartProbe: probe.Starts{FFprobe: cfg.FFprobe}, Hardware: storedHW, HardwarePending: true, TranscodeDir: cfg.TranscodeDir,
		MaxTranscodesEnv: envMaxTranscodes(cfg.MaxTranscodes),
		RetestHardware: func(ctx context.Context) hw.Hardware {
			return hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
		},
		SubtitleDir:    filepath.Join(cfg.TranscodeDir, "subs"),
		AdminHosts:     cfg.AdminHosts,
		TrustedProxies: cfg.TrustedProxies,
		MediaDir:       cfg.MediaDir, CustomURL: cfg.CustomURL, CustomURLSource: customURLSource, CustomURLRejected: customURLRejected, BuiltinTMDBKey: cfg.BuiltinTMDBKey,
		AddressMode: addressMode, Address: addr,
		WebURL: func() string { return webURL(api.CustomURL(), addr.Hostname(), cfg.HTTPSPort, addr.Internet()) },
		LANURL: func() string {
			if api.CustomURL() != "" {
				return ""
			}
			return lanURL(addr.LANHostname(), cfg.HTTPSPort)
		},
		HTTPSPort: cfg.HTTPSPort, HTTPPort: cfg.HTTPPort,
		FFmpeg: cfg.FFmpeg, Version: version, Logger: log, Context: ctx,
	})
	addr.handler = api.TVHandler()
	matcher.SetRatingCountry(api.RatingCountry)
	tmdbClient.SetLanguage(api.MetadataLanguage)

	// The address is applied before the admin listener opens, so no admin
	// request (PUT /settings) can change it and then be overwritten by this.
	if err := addr.ApplyAddress(addressMode, cfg.CustomURL); err != nil {
		stop()
		addr.Stop(context.Background())
		mgr.Close()
		bg.Wait()
		if errors.Is(err, httpapi.ErrTVPortInUse) {
			return serveError("tv", cfg.HTTPSPort, err)
		}
		return err
	}
	// The admin screen opens next; the hardware test runs in the background.
	adminSrv := newServer(ctx, cfg.HTTPPort, api.AdminHandler(), nil, log, "admin")
	adminLn, err := net.Listen("tcp", adminSrv.Addr)
	if err != nil {
		stop()
		addr.Stop(context.Background())
		mgr.Close()
		bg.Wait()
		return serveError("admin", cfg.HTTPPort, err)
	}
	errc := make(chan error, 1)
	go func() {
		if err := adminSrv.Serve(adminLn); !errors.Is(err, http.ErrServerClosed) {
			errc <- serveError("admin", cfg.HTTPPort, err)
		}
	}()
	log.Info("admin API on http", "port", cfg.HTTPPort)
	api.ResumeRefetches() // after both listeners are up: an unfinished re-fetch of age ratings (or the one after the upgrade) or texts

	if addressMode == httpapi.AddressUnset {
		log.Info("no address for the TVs set up yet: Yomi Connect and the TV API stay off until you choose one in the admin screen")
	}

	bg.Go(func() {
		log.Info("testing hardware")
		hardware := hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
		if ctx.Err() != nil { // stopped during the test: store nothing
			return
		}
		if !api.FirstHardware(ctx, hardware) { // stores it
			log.Info("hardware test at startup ignored: tested again in the meantime")
			return
		}
		log.Info("hardware", "kind", hardware.Kind, "device", hardware.Device, "h264", hardware.H264,
			"hevc", hardware.HEVC, "tonemap", hardware.Tonemap, "speed4K", hardware.Speed4K)
	})

	// Resized WebP versions of the images, in the background at the lowest
	// priority: a first sweep (images downloaded before this version, or
	// left over from the last run) two minutes after startup, so the
	// startup scan and hardware test usually go first; then after every
	// round that downloaded images.
	bg.Go(func() { variantWorker.Run(ctx, 2*time.Minute) })

	// Through api, so loop scans can be stopped and their outcome is stored.
	bg.Go(func() { scanLoop(ctx, database, api, matcher, eventLog, scanInterval, log) })

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("stopping…")
	case runErr = <-errc:
		stop() // cancels ctx: scans, Connect and sessions stop
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The admin server first, so no address change starts during shutdown.
	if err := adminSrv.Shutdown(shutCtx); err != nil {
		log.Warn("stopping server", "address", adminSrv.Addr, "err", err)
	}
	addr.Stop(shutCtx)
	mgr.Close() // stops all ffmpeg processes
	api.Wait()
	bg.Wait()
	log.Info("stopped")
	return runErr
}

// newServer creates an http.Server. Requests get ctx as their base, so
// running streams and subtitle extractions stop on shutdown.
func newServer(ctx context.Context, port int, h http.Handler, tlsCfg *tls.Config, log *slog.Logger, name string) *http.Server {
	return &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           readBodyWithin(h),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          serverErrorLog(log, name),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}

// envMaxTranscodes returns n only when YOMI_MAX_TRANSCODES is set, so the
// settings can tell the environment from the default.
func envMaxTranscodes(n int) int {
	if os.Getenv("YOMI_MAX_TRANSCODES") == "" {
		return 0
	}
	return n
}
