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
	database, err := db.Open(filepath.Join(cfg.ConfigDir, "yomi.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer database.Close()

	// Custom URL: YOMI_CUSTOM_URL, otherwise the setting (active after a restart).
	envURL := cfg.CustomURL
	var customURLSource, customURLRejected string
	if cfg.CustomURL, customURLSource, err = effectiveCustomURL(ctx, database, envURL); err != nil {
		log.Warn("custom URL ignored", "err", err)
		var inv *invalidCustomURLError
		if errors.As(err, &inv) {
			customURLRejected = inv.URL
		}
	}
	log.Info("Yomi Server starting", "version", version, "configDir", cfg.ConfigDir, "mediaDir", cfg.MediaDir,
		"transcodeDir", cfg.TranscodeDir, "httpsPort", cfg.HTTPSPort, "httpPort", cfg.HTTPPort,
		"customURL", cfg.CustomURL, "customURLFromEnv", envURL != "", "advertiseIP", cfg.AdvertiseIP,
		"builtinTMDBKey", cfg.BuiltinTMDBKey != "")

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

	log.Info("testing hardware")
	hardware := hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
	if ctx.Err() != nil { // stopped during the test: store nothing
		mgr.Close()
		bg.Wait()
		return nil
	}
	if err := hw.Save(ctx, database, hardware); err != nil {
		log.Warn("storing hardware failed", "err", err)
	}
	log.Info("hardware", "kind", hardware.Kind, "device", hardware.Device, "h264", hardware.H264,
		"hevc", hardware.HEVC, "tonemap", hardware.Tonemap, "speed4K", hardware.Speed4K)

	authSvc := auth.New(database, time.Now)
	eventLog := events.New(database, time.Now)
	connSvc := connect.NewService(cfg, database, authSvc, connect.Options{Logger: log, Events: eventLog})
	if err := connSvc.Start(ctx); err != nil {
		return fmt.Errorf("start yomi connect: %w", err)
	}
	_, statErr := os.Stat("/.dockerenv")
	if ip, err := connect.DetectLANIP(); dockerBridgeWarning(statErr == nil, cfg.AdvertiseIP, cfg.CustomURL, ip, err) {
		log.Warn("the server probably runs in a Docker bridge network and finds no address the TV can reach; "+
			"choose network type Host or set YOMI_ADVERTISE_IP to the IP address of the Unraid server",
			"foundAddress", ip, "err", err)
	}

	imgStore := images.New(filepath.Join(cfg.ConfigDir, "images"))
	var api *httpapi.API // the key function is only called after New
	tmdbClient := tmdb.New(func() string { return api.TMDBKey() }, "", "")
	matcher := tmdb.NewMatcher(database, tmdbClient, imgStore)
	scanner := scan.New(database, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		return probe.Run(ctx, cfg.FFprobe, path)
	}, time.Now)

	api = httpapi.New(httpapi.Config{
		DB: database, Auth: authSvc, Player: httpapi.NewManagerPlayer(mgr), Connect: connSvc,
		Scanner: scanner, Matcher: matcher, Search: tmdbClient, Images: imgStore, Events: eventLog,
		Hardware: hardware, TranscodeDir: cfg.TranscodeDir,
		MaxTranscodesEnv: envMaxTranscodes(cfg.MaxTranscodes),
		RetestHardware: func(ctx context.Context) hw.Hardware {
			return hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
		},
		SubtitleDir: filepath.Join(cfg.TranscodeDir, "subs"),
		AdminHosts:  cfg.AdminHosts,
		MediaDir:    cfg.MediaDir, CustomURL: cfg.CustomURL, CustomURLSource: customURLSource, CustomURLRejected: customURLRejected, BuiltinTMDBKey: cfg.BuiltinTMDBKey,
		FFmpeg: cfg.FFmpeg, Version: version, Logger: log, Context: ctx,
	})
	matcher.SetRatingCountry(api.RatingCountry)
	api.ResumeRatingRefetch() // an unfinished re-fetch of age ratings (or the one after the upgrade)

	tlsCfg, err := connSvc.TLSConfig(ctx) // nil with a custom URL
	if err != nil {
		return fmt.Errorf("start certificate management: %w", err)
	}
	tvSrv := newServer(ctx, cfg.HTTPSPort, api.TVHandler(), tlsCfg, log, "tv")
	adminSrv := newServer(ctx, cfg.HTTPPort, api.AdminHandler(), nil, log, "admin")

	errc := make(chan error, 2)
	serve := func(s *http.Server, name string, port int) {
		var err error
		if s.TLSConfig != nil {
			err = s.ListenAndServeTLS("", "")
		} else {
			err = s.ListenAndServe()
		}
		if !errors.Is(err, http.ErrServerClosed) {
			errc <- serveError(name, port, err)
		}
	}
	go serve(tvSrv, "tv", cfg.HTTPSPort)
	go serve(adminSrv, "admin", cfg.HTTPPort)
	if tlsCfg != nil {
		log.Info("TV API on https; requesting a certificate… on the first start it can take a few minutes before the TV can connect",
			"port", cfg.HTTPSPort)
	} else {
		log.Info("TV API on http behind the custom URL (your own proxy provides https)",
			"port", cfg.HTTPSPort, "customURL", cfg.CustomURL)
	}
	log.Info("admin API on http", "port", cfg.HTTPPort)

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
	for _, s := range []*http.Server{tvSrv, adminSrv} {
		if err := s.Shutdown(shutCtx); err != nil {
			log.Warn("stopping server", "address", s.Addr, "err", err)
		}
	}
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
		Handler:           h,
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
