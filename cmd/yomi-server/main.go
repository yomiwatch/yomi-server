// Command yomi-server is Yomi's media server.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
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
	"github.com/yomiwatch/yomi-server/internal/fingerprint"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/lanannounce"
	"github.com/yomiwatch/yomi-server/internal/listen"
	"github.com/yomiwatch/yomi-server/internal/logfile"
	"github.com/yomiwatch/yomi-server/internal/opensubtitles"
	"github.com/yomiwatch/yomi-server/internal/picworker"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/segworker"
	"github.com/yomiwatch/yomi-server/internal/speech"
	"github.com/yomiwatch/yomi-server/internal/stills"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subworker"
	"github.com/yomiwatch/yomi-server/internal/theintrodb"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
	"github.com/yomiwatch/yomi-server/internal/trailerrelay"
	"github.com/yomiwatch/yomi-server/internal/updates"
	"github.com/yomiwatch/yomi-server/internal/upgrade"
	"github.com/yomiwatch/yomi-server/internal/watch"
	"github.com/yomiwatch/yomi-server/internal/youtube"
)

// Set at build time with -ldflags "-X main.version=... -X main.builtinTMDBKey=...
// -X main.builtinOpenSubtitlesKey=...".
var (
	version                 = "dev"
	builtinTMDBKey          = ""
	builtinOpenSubtitlesKey = ""
)

const scanInterval = 15 * time.Minute

// fullScanEvery: a library the watcher covers is scanned in full this often
// (and at the start), as a safety net; see scanLoop.
const fullScanEvery = 24 * time.Hour

// readConns is the number of read-only database connections.
const readConns = 4

// parseServerArgs parses the flags of the server itself (no subcommand).
// Anything else, such as a mistyped subcommand, prints the usage and gives
// ok false: the caller exits 2 instead of starting a server.
func parseServerArgs(args []string, stderr io.Writer) (check, ok bool) {
	fset := flag.NewFlagSet("yomi-server", flag.ContinueOnError)
	fset.SetOutput(stderr)
	hc := fset.Bool("healthcheck", false, "check whether the admin API responds (for Docker HEALTHCHECK)")
	fset.Usage = func() {
		fmt.Fprintln(stderr, "Usage: yomi-server [--healthcheck]")
		fmt.Fprintln(stderr, "       yomi-server update [--check] [--version V] [--restore-backup] [--yes]")
		fmt.Fprintln(stderr, "       yomi-server reset-password <username>")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		return false, false
	}
	if fset.NArg() != 0 {
		fmt.Fprintf(stderr, "Unknown command %q.\n", fset.Arg(0))
		fset.Usage()
		return false, false
	}
	return *hc, true
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runResetPassword(ctx, os.Args[2:], os.Getenv, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	if len(os.Args) > 1 && os.Args[1] == "update" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := newUpdater(version).run(ctx, os.Args[2:])
		stop()
		os.Exit(code)
	}
	check, ok := parseServerArgs(os.Args[1:], os.Stderr)
	if !ok {
		os.Exit(2)
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	for _, old := range cfg.Deprecated {
		log.Warn("environment variable renamed", "old", old, "new", config.Renamed(old))
	}
	if check {
		if err := healthcheck("http://127.0.0.1:" + strconv.Itoa(cfg.Port)); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	// The log also goes to a file per day in <config>/logs, kept for a week,
	// so it can be read back after the container's own output is gone (a
	// new container after an update, a restart).
	logs := logfile.New(filepath.Join(cfg.ConfigDir, "logs"), logKeepDays, time.Local, nil)
	log = slog.New(slog.NewJSONHandler(io.MultiWriter(logs, os.Stderr), &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	if err := run(cfg, log); err != nil {
		var pe *portInUseError
		var nse *db.NewerSchemaError
		if errors.As(err, &nse) {
			hint := "install that version again (see the docs: Updating); backups are in " + filepath.Join(cfg.ConfigDir, "backups")
			if nse.Backup != "" {
				hint = "install that version again, or restore the backup (see the docs: Updating)"
			}
			log.Error("database is from a newer Yomi", "have", nse.Have, "know", nse.Know,
				"backup", nse.Backup, "hint", hint)
		} else if errors.As(err, &pe) {
			log.Error(pe.Error(), "port", pe.Port, "env", "YOMI_PORT")
		} else {
			log.Error("server stopped with an error", "err", err)
		}
		os.Exit(1)
	}
}

// logKeepDays: the log files of today and this many days before it are kept.
const logKeepDays = 7

func run(cfg config.Config, log *slog.Logger) error {
	if cfg.BuiltinTMDBKey == "" {
		cfg.BuiltinTMDBKey = builtinTMDBKey
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Home (behind a router) or VPS (a public address), decided once.
	hosting := connect.DetectHosting(cfg.Hosting, cfg.AdvertiseIP)
	hostingMode := "home"
	if hosting.VPS {
		hostingMode = "vps"
	}
	log.Info("hosting", "mode", hostingMode, "reason", hosting.Reason)

	if err := os.MkdirAll(cfg.ConfigDir, 0o700); err != nil {
		return fmt.Errorf("create config folder: %w", err)
	}
	dbPath := filepath.Join(cfg.ConfigDir, "yomi.db")
	database, dbCreated, err := db.OpenWithInfo(dbPath) // the single writer; migrates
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
	if hosting.VPS {
		// Set up from the first start, stored as if the owner had chosen it.
		if m := vpsAddressMode(addressMode, cfg.CustomURL); m != addressMode {
			if err := storeAddressMode(ctx, database, m); err != nil {
				return err
			}
			addressMode = m
		}
		if addressMode == httpapi.AddressCustom {
			log.Info("VPS mode: the setup link uses the custom URL")
		} else {
			log.Info("VPS mode: registering with Yomi Connect for a certificate and the setup link")
		}
	}
	if addressMode != httpapi.AddressCustom { // a stored custom URL only counts in custom mode
		cfg.CustomURL, customURLSource = "", ""
	}
	log.Info("Yomi Server starting", "version", version, "configDir", cfg.ConfigDir, "mediaDir", cfg.MediaDir,
		"transcodeDir", cfg.TranscodeDir, "port", cfg.Port,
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
	// Yomi Connect runs only once an address is set up, and switches live
	// when the admin changes it.
	addr := newAddressController(ctx, cfg, log, func(c config.Config) connectService {
		return connect.NewService(c, database, authSvc, connect.Options{Logger: log, Events: eventLog, VPS: hosting.VPS})
	})
	var storedKey string
	_ = database.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'connect_tmdb_key'`).Scan(&storedKey)
	addr.SetStoredKey(storedKey)
	addr.onConnect = func() {
		if hosting.VPS { // no LAN address by design: nothing to warn about
			return
		}
		_, statErr := os.Stat("/.dockerenv")
		if ip, err := connect.DetectLANIP(); dockerBridgeWarning(statErr == nil, cfg.AdvertiseIP, "", ip, err) {
			log.Warn("the server probably runs in a Docker bridge network and finds no address the TV can reach; "+
				"choose network type Host or set YOMI_ADVERTISE_IP to the IP address of the Unraid server",
				"foundAddress", ip, "err", err)
		}
	}

	// Until the test below is done, playback uses the result of the last start.
	storedHW, haveHW, err := hw.Load(ctx, database)
	if err != nil {
		log.Warn("reading the stored hardware failed", "err", err)
	}

	imgStore := images.New(filepath.Join(cfg.ConfigDir, "images"))
	// The TV gets resized WebP versions of the images; variantWorker makes them.
	imgStore.Resizer = images.FFmpeg{Path: cfg.FFmpeg}
	imgStore.Focuser = images.FFmpeg{Path: cfg.FFmpeg}
	var api *httpapi.API // the key function is only called after New
	tmdbClient := tmdb.New(func() string { return api.TMDBKey() }, "", "")
	matcher := tmdb.NewMatcher(database, tmdbClient, imgStore)
	matcher.SetLogger(log)
	variantWorker := tmdb.NewVariantWorker(database, imgStore, log)
	// Episodes without a still (none on TMDB) get a frame from their video.
	stillWorker := stills.New(database, imgStore, images.FFmpeg{Path: cfg.FFmpeg}, tmdbClient.HasKey,
		variantWorker.Nudge, log)
	matcher.OnImages(func() { variantWorker.Nudge(); stillWorker.Nudge() })
	scanner := scan.New(database, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		return probe.Run(ctx, cfg.FFprobe, path)
	}, time.Now)
	scanner.SetMediaDir(cfg.MediaDir)

	checker := &updates.Checker{URL: cfg.UpdateURL, Version: version, Log: log,
		Enabled: func(ctx context.Context) bool { return updateCheckEnabled(ctx, readDB) }}
	var deprecated []httpapi.DeprecatedEnv
	for _, old := range cfg.Deprecated {
		deprecated = append(deprecated, httpapi.DeprecatedEnv{Old: old, New: config.Renamed(old)})
	}

	// Subtitles from the enabled providers, at the configured times and on
	// demand. Always wired: without an active provider it answers
	// subtitles_off, and settings saved later take effect without a restart.
	// The worker and the admin API share the providers.
	subProviders := []subprovider.Provider{
		opensubtitles.NewProvider(cmp.Or(cfg.OpenSubtitlesKey, builtinOpenSubtitlesKey), "Yomi v"+version),
	}
	// Subtitles of a video without a reference subtitle are checked
	// against its speech, cached in the worker's folder of the file.
	speechSource := speech.Source{FFmpeg: cfg.FFmpeg, CacheDir: func(id int64) string {
		return subworker.SubtitleDir(cfg.ConfigDir, id)
	}}
	subWorker := subworker.New(subworker.Config{
		DB: database, ReadDB: readDB, ConfigDir: cfg.ConfigDir,
		Extract: func(ctx context.Context, fileID int64, path string, index int) ([]byte, error) {
			return api.SubtitleVTT(ctx, fileID, path, index)
		},
		Speech:           speechSource.Speech,
		CachedSpeech:     speechSource.Cached,
		Providers:        subProviders,
		MetadataLanguage: func(context.Context) string { return api.MetadataLanguage() },
		Events:           eventLog, Logger: log,
		// A big library's first run goes on at the next run time.
		RunBudget: 2 * time.Hour,
	})

	// Segments (intro, recap, credits) from the files' chapters, from
	// TheIntroDB and from the audio of the episodes of a season: every
	// minute, and the items a TV opens first. TheIntroDB is a provider on
	// the Providers page (added by default, anonymous). Audio analysis
	// needs ffmpeg with the chromaprint muxer.
	audioAvailable := fingerprint.Available(ctx, cfg.FFmpeg)
	if !audioAvailable {
		log.Warn("ffmpeg cannot fingerprint audio (no chromaprint muxer): audio analysis of segments is not available", "ffmpeg", cfg.FFmpeg)
	}
	introClient := theintrodb.New("Yomi v" + version)
	segProviders := []providers.Entry{segworker.Entry(introClient)}
	segWorker := segworker.New(segworker.Config{
		DB: database, ReadDB: readDB, FFprobe: cfg.FFprobe, Client: introClient,
		Providers: segProviders, Events: eventLog, Logger: log,
		Print: fingerprint.Source{FFmpeg: cfg.FFmpeg, CacheDir: func(id int64) string {
			return fingerprint.Dir(cfg.ConfigDir, id)
		}}.Print,
		AudioAvailable: audioAvailable,
	})

	// Text burned into the bottom of the picture of the played files with a
	// subtitle in a wanted language, so subtitles over it move to the top:
	// every minute, one ffmpeg at a time, while nobody watches.
	picWorker := picworker.New(picworker.Config{
		DB: database, ReadDB: readDB, FFmpeg: cfg.FFmpeg, Logger: log,
		MetadataLanguage: func(context.Context) string { return api.MetadataLanguage() },
		Hardware:         func() hw.Hardware { return api.Hardware() },
	})

	// Scans a library soon after its files change. It scans through api
	// (assigned just below), like the scan loop, and api calls its Reload.
	w := watch.New(func(ctx context.Context) ([]watch.Library, error) {
		rows, err := readDB.QueryContext(ctx, `SELECT id, path FROM libraries ORDER BY id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var libs []watch.Library
		for rows.Next() {
			var l watch.Library
			if err := rows.Scan(&l.ID, &l.Path); err != nil {
				return nil, err
			}
			libs = append(libs, l)
		}
		return libs, rows.Err()
	}, func(ctx context.Context, id int64) bool {
		return len(scanLibraries(ctx, api, matcher, eventLog, []int64{id}, log, false)) > 0
	}, log, watch.Options{})
	api = httpapi.New(httpapi.Config{
		OnLibrariesChanged: w.Reload,
		Updates:            checker, Install: cfg.Install, Deprecated: deprecated,
		DB: database, ReadDB: readDB, Auth: authSvc, Player: httpapi.NewManagerPlayer(mgr), Connect: addr,
		Scanner: scanner, Matcher: matcher, Search: tmdbClient, Images: imgStore, Events: eventLog,
		// YouTube trailers play in Yomi's own players: the server reads the
		// stream and passes it on, so no YouTube player and no ads.
		Trailers: &httpapi.Trailers{
			Key:   tmdbClient.TrailerKey,
			HLS:   (&youtube.Reader{Client: &http.Client{Timeout: 20 * time.Second}}).HLS,
			Relay: &trailerrelay.Relay{Client: &http.Client{Transport: relayTransport()}, Prefix: "/api/v1/trailers/relay/"},
		},
		StartProbe: probe.Starts{FFprobe: cfg.FFprobe}, Hardware: storedHW, HardwarePending: true, TranscodeDir: cfg.TranscodeDir,
		MaxTranscodesEnv: envMaxTranscodes(cfg.MaxTranscodes),
		RetestHardware: func(ctx context.Context) hw.Hardware {
			return hw.Detect(ctx, cfg.FFmpeg, hw.DefaultRunner)
		},
		SubtitleDir:     filepath.Join(cfg.TranscodeDir, "subs"),
		SubtitleService: subWorker, SubtitleProviders: subProviders,
		PictureText:    picWorker,
		SegmentService: segWorker, Providers: segProviders,
		AudioAvailable: audioAvailable,
		AdminHosts:     cfg.AdminHosts,
		TrustedProxies: cfg.TrustedProxies,
		MediaDir:       cfg.MediaDir, CustomURL: cfg.CustomURL, CustomURLSource: customURLSource, CustomURLRejected: customURLRejected, BuiltinTMDBKey: cfg.BuiltinTMDBKey,
		AddressMode: addressMode, Address: addr,
		WebURL: func() string { return webURL(api.CustomURL(), addr.Hostname(), cfg.Port, addr.Internet()) },
		LANURL: func() string {
			if api.CustomURL() != "" {
				return ""
			}
			return lanURL(addr.LANHostname(), cfg.Port)
		},
		Port:   cfg.Port,
		VPS:    hosting.VPS,
		FFmpeg: cfg.FFmpeg, Version: version, Logger: log, Context: ctx,
	})
	matcher.SetRatingCountry(api.RatingCountry)
	tmdbClient.SetLanguage(api.MetadataLanguage)

	// The port opens before the address is applied, so a taken port is
	// reported before Connect starts; it serves plain http until the
	// address says otherwise (addr.TLS), so the admin screen works from the
	// first start. The address is applied before serving, so no admin
	// request (PUT /settings) can change it and then be overwritten by this.
	srv := newServer(ctx, cfg.Port, api.Handler(), nil, log, "server")
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		stop()
		mgr.Close()
		bg.Wait()
		return serveError(cfg.Port, err)
	}
	if err := addr.ApplyAddress(addressMode, cfg.CustomURL); err != nil {
		stop()
		ln.Close()
		addr.Stop()
		mgr.Close()
		bg.Wait()
		return err
	}
	// The hardware test runs in the background.
	errc := make(chan error, 1)
	go func() {
		if err := srv.Serve(listen.Sniff(ln, addr.TLS, 5*time.Second)); !errors.Is(err, http.ErrServerClosed) {
			errc <- serveError(cfg.Port, err)
		}
	}()
	log.Info("serving the admin screen, the web app and the TV API", "port", cfg.Port)
	api.ResumeRefetches() // after the listener is up: an unfinished re-fetch of age ratings (or the one after the upgrade) or texts

	if hosting.VPS {
		bg.Go(func() {
			watchSetupLink(ctx, log, func() setupState {
				return vpsSetupState(api.CustomURL(), addr.Hostname(), cfg.Port, addr.Status(), addr.Internet())
			}, api.SetupToken, setupLinkInterval)
		})
	} else if addressMode == httpapi.AddressUnset {
		log.Info("no address for the TVs set up yet: Yomi Connect stays off and the port serves plain http until you choose one in the admin screen")
	}

	// Bonjour (_yomi._tcp), so the iPhone app finds this server on the home
	// network; follows the setting, the server name and the address.
	bg.Go(func() {
		watchAnnouncement(ctx, log, func() (announcement, bool) {
			return wantAnnouncement(api.AnnounceOnLAN(ctx), hosting.VPS, api.ServerName(ctx),
				webURL(api.CustomURL(), addr.Hostname(), cfg.Port, addr.Internet()), cfg.Port)
		}, lanResponder{lanannounce.New(log)}, announceInterval)
	})

	bg.Go(func() {
		// The test encodes 4K pictures and tries the GPU: only when something
		// it depends on changed (Yomi, ffmpeg, the kernel, the GPU) or the
		// result is a week old. "Test hardware again" always tests.
		if haveHW && storedHW.StillValid(hw.Fingerprint(ctx, cfg.FFmpeg, hw.DefaultRunner, hw.Options{}), time.Now()) {
			if api.FirstHardware(ctx, storedHW) {
				log.Info("hardware unchanged since the last test", "kind", storedHW.Kind, "testedAt", storedHW.TestedAt)
			}
			return
		}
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
			"hevc", hardware.HEVC, "tonemap", hardware.Tonemap, "tonemapX", hardware.TonemapX, "lowPowerH264", hardware.LowPowerH264, "lowPowerHEVC", hardware.LowPowerHEVC, "decode", hardware.Decode, "openCL", hardware.OpenCL, "speed4K", hardware.Speed4K)
	})

	// One-off work after an upgrade, in the background so it never delays
	// the start. New tasks go in this list (name never reused); a task that
	// fails runs again at the next start. A new database has nothing to
	// upgrade, so it records all of them as done.
	upgradeTasks := []upgrade.Task{
		// Version 20: the TMDB collections of movies matched before it.
		{Name: "collections", Run: matcher.BackfillCollections},
		// Version 24: the subtitle languages and width of files scanned before it.
		{Name: "file_sub_langs", Run: func(ctx context.Context) error { return subs.BackfillProbeColumns(ctx, database) }},
		// The sync follows a staircase of small jumps (ad breaks): sidecars
		// marked out of sync before are checked again.
		{Name: "subsync_staircase", Run: func(ctx context.Context) error { return subs.RecheckOutOfSync(ctx, database) }},
		// A recap from the audio now opens the episode (within 15 s, counted
		// from 0): seasons with a later one are analysed again.
		{Name: "audio_recap_lead", Run: func(ctx context.Context) error { return segworker.RedoLateAudioRecaps(ctx, database) }},
	}
	bg.Go(func() {
		if dbCreated {
			if err := upgrade.MarkAllDone(ctx, database, upgradeTasks); err != nil {
				log.Warn("recording upgrade tasks failed", "err", err)
			}
			return
		}
		upgrade.Run(ctx, database, upgradeTasks, log)
	})

	// Resized WebP versions of the images, in the background at the lowest
	// priority: a first sweep (images downloaded before this version, or
	// left over from the last run) two minutes after startup, so the
	// startup scan and hardware test usually go first; then after every
	// round that downloaded images.
	bg.Go(func() { variantWorker.Run(ctx, 2*time.Minute) })
	bg.Go(func() { stillWorker.Run(ctx, 3*time.Minute) })

	// Through api, so loop scans can be stopped and their outcome is stored.
	bg.Go(func() { scanLoop(ctx, database, api, matcher, eventLog, scanInterval, fullScanEvery, w.Covered, log) })

	bg.Go(func() { w.Run(ctx) })

	bg.Go(func() { checker.Run(ctx) })

	bg.Go(func() { subWorker.Run(ctx) })

	bg.Go(func() { segWorker.Run(ctx) })

	bg.Go(func() { picWorker.Run(ctx) })

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("stopping…")
	case runErr = <-errc:
		stop() // cancels ctx: scans, Connect and sessions stop
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The server first, so no address change starts during shutdown.
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Warn("stopping server", "address", srv.Addr, "err", err)
		srv.Close() // streams that do not end by themselves
	}
	addr.Stop()
	mgr.Close() // stops all ffmpeg processes
	api.Wait()
	bg.Wait()
	log.Info("stopped")
	return runErr
}

// newServer creates an http.Server. Requests get ctx as their base, so
// running streams and subtitle extractions stop on shutdown. Instead of a
// ReadTimeout and WriteTimeout (one limit for every route), the body is
// read within bodyReadTimeout (readBodyWithin) and every request gets a
// write deadline for its kind (writeWithin).
func newServer(ctx context.Context, port int, h http.Handler, tlsCfg *tls.Config, log *slog.Logger, name string) *http.Server {
	return &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           writeWithin(readBodyWithin(h)),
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
