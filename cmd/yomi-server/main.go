// Command yomi-server is de mediaserver van Yomi.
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

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/config"
	"github.com/flowan/yomi-server/internal/connect"
	"github.com/flowan/yomi-server/internal/db"
	"github.com/flowan/yomi-server/internal/httpapi"
	"github.com/flowan/yomi-server/internal/hw"
	"github.com/flowan/yomi-server/internal/images"
	"github.com/flowan/yomi-server/internal/play"
	"github.com/flowan/yomi-server/internal/probe"
	"github.com/flowan/yomi-server/internal/scan"
	"github.com/flowan/yomi-server/internal/tmdb"
)

// Gezet bij het bouwen met -ldflags "-X main.version=... -X main.builtinTMDBKey=...".
var (
	version        = "dev"
	builtinTMDBKey = ""
)

const scanInterval = 15 * time.Minute

func main() {
	check := flag.Bool("healthcheck", false, "controleer of de beheer-API antwoordt (voor Docker HEALTHCHECK)")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Error("configuratie ongeldig", "err", err)
		os.Exit(1)
	}
	if *check {
		if err := healthcheck("http://127.0.0.1:" + strconv.Itoa(cfg.HTTPPort)); err != nil {
			fmt.Fprintln(os.Stderr, "niet gezond:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(cfg, log); err != nil {
		log.Error("server gestopt met een fout", "err", err)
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
		return fmt.Errorf("configuratiemap aanmaken: %w", err)
	}
	database, err := db.Open(filepath.Join(cfg.ConfigDir, "yomi.db"))
	if err != nil {
		return fmt.Errorf("database openen: %w", err)
	}
	defer database.Close()

	// Eigen adres: YOMI_CUSTOM_URL, anders de instelling (actief na herstart).
	envURL := cfg.CustomURL
	if cfg.CustomURL, err = effectiveCustomURL(ctx, database, envURL); err != nil {
		log.Warn("eigen adres genegeerd", "err", err)
	}
	log.Info("Yomi Server start", "versie", version, "configMap", cfg.ConfigDir, "mediaMap", cfg.MediaDir,
		"transcodeMap", cfg.TranscodeDir, "httpsPoort", cfg.HTTPSPort, "httpPoort", cfg.HTTPPort,
		"eigenAdres", cfg.CustomURL, "eigenAdresUitOmgeving", envURL != "", "advertiseIP", cfg.AdvertiseIP,
		"ingebouwdeTMDBSleutel", cfg.BuiltinTMDBKey != "")

	// Maakt de transcodemap leeg; weigert een map die niet van ons is.
	mgr, err := play.NewManager(play.ManagerConfig{Dir: cfg.TranscodeDir, FFmpeg: cfg.FFmpeg, MaxTranscodes: cfg.MaxTranscodes})
	if err != nil {
		return fmt.Errorf("transcodemap %s: %w (kies een lege map voor /transcode)", cfg.TranscodeDir, err)
	}
	var bg sync.WaitGroup
	bg.Go(func() { mgr.Run(ctx) })

	log.Info("hardware wordt getest")
	hardware := hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
	if ctx.Err() != nil { // gestopt tijdens de test: niets opslaan
		mgr.Close()
		bg.Wait()
		return nil
	}
	if err := hw.Save(ctx, database, hardware); err != nil {
		log.Warn("hardware opslaan mislukt", "err", err)
	}
	log.Info("hardware", "soort", hardware.Kind, "apparaat", hardware.Device, "h264", hardware.H264,
		"hevc", hardware.HEVC, "tonemap", hardware.Tonemap, "snelheid4K", hardware.Speed4K)

	authSvc := auth.New(database, time.Now)
	connSvc := connect.NewService(cfg, database, authSvc, connect.Options{Logger: log})
	if err := connSvc.Start(ctx); err != nil {
		return fmt.Errorf("yomi connect starten: %w", err)
	}
	_, statErr := os.Stat("/.dockerenv")
	if ip, err := connect.DetectLANIP(); err == nil && dockerBridgeWarning(statErr == nil, cfg.AdvertiseIP, cfg.CustomURL, ip) {
		log.Warn("de server draait in een Docker-bridge-netwerk en geeft het adres "+ip+
			" door, dat de tv niet kan bereiken; kies netwerktype Host of zet YOMI_ADVERTISE_IP op het IP-adres van de Unraid-server",
			"adres", ip)
	}

	imgStore := images.New(filepath.Join(cfg.ConfigDir, "images"))
	var api *httpapi.API // de sleutelfunctie wordt pas na New aangeroepen
	tmdbClient := tmdb.New(func() string { return api.TMDBKey() }, "", "")
	matcher := tmdb.NewMatcher(database, tmdbClient, imgStore)
	scanner := scan.New(database, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		return probe.Run(ctx, cfg.FFprobe, path)
	}, time.Now)

	api = httpapi.New(httpapi.Config{
		DB: database, Auth: authSvc, Player: httpapi.NewManagerPlayer(mgr), Connect: connSvc,
		Scanner: scanner, Matcher: matcher, Images: imgStore,
		Hardware: hardware,
		RetestHardware: func(ctx context.Context) hw.Hardware {
			return hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
		},
		SubtitleDir: filepath.Join(cfg.TranscodeDir, "subs"),
		AdminHosts:  cfg.AdminHosts,
		MediaDir:    cfg.MediaDir, CustomURL: cfg.CustomURL, BuiltinTMDBKey: cfg.BuiltinTMDBKey,
		FFmpeg: cfg.FFmpeg, Version: version, Logger: log, Context: ctx,
	})

	tlsCfg, err := connSvc.TLSConfig(ctx) // nil bij een eigen adres
	if err != nil {
		return fmt.Errorf("certificaatbeheer starten: %w", err)
	}
	tvSrv := newServer(ctx, cfg.HTTPSPort, api.TVHandler(), tlsCfg, log, "tv")
	adminSrv := newServer(ctx, cfg.HTTPPort, api.AdminHandler(), nil, log, "beheer")

	errc := make(chan error, 2)
	serve := func(s *http.Server, name string) {
		var err error
		if s.TLSConfig != nil {
			err = s.ListenAndServeTLS("", "")
		} else {
			err = s.ListenAndServe()
		}
		if !errors.Is(err, http.ErrServerClosed) {
			errc <- fmt.Errorf("%s-server op %s: %w", name, s.Addr, err)
		}
	}
	go serve(tvSrv, "tv")
	go serve(adminSrv, "beheer")
	if tlsCfg != nil {
		log.Info("tv-API op https; certificaat wordt aangevraagd… bij de eerste start kan het enkele minuten duren voordat de tv verbinding kan maken",
			"poort", cfg.HTTPSPort)
	} else {
		log.Info("tv-API op http achter het eigen adres (de eigen proxy verzorgt https)",
			"poort", cfg.HTTPSPort, "eigenAdres", cfg.CustomURL)
	}
	log.Info("beheer-API op http", "poort", cfg.HTTPPort)

	bg.Go(func() { scanLoop(ctx, database, scanner, matcher, scanInterval, log) })

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("stoppen…")
	case runErr = <-errc:
		stop() // annuleert ctx: scans, Connect en sessies stoppen
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range []*http.Server{tvSrv, adminSrv} {
		if err := s.Shutdown(shutCtx); err != nil {
			log.Warn("server stoppen", "adres", s.Addr, "err", err)
		}
	}
	mgr.Close() // stopt alle ffmpeg-processen
	api.Wait()
	bg.Wait()
	log.Info("gestopt")
	return runErr
}

// newServer maakt een http.Server. Verzoeken krijgen ctx als basis, zodat
// lopende streams en ondertitelextracties stoppen bij het afsluiten.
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
