package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/yomiwatch/yomi-connect/protocol"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// secretPathRe finds paths with a token in them: streams and subtitles.
var secretPathRe = regexp.MustCompile(`/api/v1/(stream|subtitles)/\S*`)

// redactPath hides everything after /api/v1/stream/ and /api/v1/subtitles/,
// so tokens in those paths never end up in the log.
func redactPath(s string) string {
	return secretPathRe.ReplaceAllString(s, "/api/v1/$1/[redacted]")
}

// serverErrorLog is the ErrorLog for an http.Server: messages go to slog,
// with token paths redacted.
func serverErrorLog(l *slog.Logger, server string) *log.Logger {
	return log.New(errorLogWriter{l, server}, "", 0)
}

type errorLogWriter struct {
	l      *slog.Logger
	server string
}

func (w errorLogWriter) Write(p []byte) (int, error) {
	msg := redactPath(strings.TrimSpace(string(p)))
	level := slog.LevelWarn
	// Aborted handshakes (scanners, TVs that reconnect) are noise.
	if strings.HasPrefix(msg, "http: TLS handshake error") {
		level = slog.LevelDebug
	}
	w.l.Log(context.Background(), level, "http server", "server", w.server, "message", msg)
	return len(p), nil
}

// transcodeDirError makes play.NewManager's error clearer. play already
// names the folder (and says "choose an empty folder" for a foreign
// folder); for missing write permission we point at PUID/PGID.
func transcodeDirError(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (no write permission; check PUID/PGID and the owner of the folder)", err)
	}
	return err
}

// effectiveCustomURL returns the custom URL and its source: YOMI_CUSTOM_URL
// (already checked by config.Load, source "env") wins, otherwise the
// custom_url setting from the database (source "setting"); none gives "", "".
// An invalid setting gives "", "" and an *invalidCustomURLError (to report,
// and to show in the settings).
func effectiveCustomURL(ctx context.Context, d *sql.DB, env string) (u, source string, err error) {
	if env != "" {
		return env, "env", nil
	}
	err = d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'custom_url'`).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read setting custom_url: %w", err)
	}
	u = strings.TrimSpace(u)
	if u == "" {
		return "", "", nil
	}
	if err := protocol.ValidCustomURL(u, connect.Zone); err != nil {
		return "", "", &invalidCustomURLError{URL: u, Err: err}
	}
	return u, "setting", nil
}

// invalidCustomURLError: the custom_url setting was rejected at startup.
type invalidCustomURLError struct {
	URL string // the stored value, trimmed
	Err error
}

func (e *invalidCustomURLError) Error() string {
	return fmt.Sprintf("custom URL %q from the settings is invalid: %v", e.URL, e.Err)
}

func (e *invalidCustomURLError) Unwrap() error { return e.Err }

var dockerBridgeNet = netip.MustParsePrefix("172.16.0.0/12")

// dockerBridgeWarning reports whether the server probably hands an
// unreachable Docker bridge address (172.16.0.0/12) to Yomi Connect: in
// Docker, without YOMI_ADVERTISE_IP and without a custom URL. If
// DetectLANIP found no address (detectErr), there is nothing usable to
// hand over either.
func dockerBridgeWarning(inDocker bool, advertiseIP, customURL, detectedIP string, detectErr error) bool {
	if !inDocker || advertiseIP != "" || customURL != "" {
		return false
	}
	if detectErr != nil {
		return true
	}
	ip, err := netip.ParseAddr(detectedIP)
	return err == nil && dockerBridgeNet.Contains(ip)
}

// libraryScanner and enricher are the parts of httpapi.API (which scans
// through scan.Scanner, registers the scan so the admin API can stop it,
// and stores the library's last scan) and tmdb.Matcher the scan loop uses.
type libraryScanner interface {
	ScanLibrary(ctx context.Context, libraryID int64) (scan.Result, error)
}

// ratingRefetchResumer is implemented by httpapi.API: it continues an
// unfinished re-fetch of age ratings in the background.
type ratingRefetchResumer interface {
	ResumeRatingRefetch()
}

type enricher interface {
	EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error)
	BackfillRatings(ctx context.Context, limit int) (int, error)
}

// scanAll scans all libraries one after the other and then enriches with
// TMDB. scan.Scanner runs only one scan at a time, so a scan from the admin
// API waits for this round (and vice versa). Each scan's outcome goes to
// the event log ev (nil: none).
func scanAll(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, ev *events.Log, l *slog.Logger) {
	if ctx.Err() != nil {
		return
	}
	rows, err := d.QueryContext(ctx, `SELECT id FROM libraries ORDER BY id`)
	if err != nil {
		l.Warn("reading libraries failed", "err", err)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			l.Warn("reading libraries failed", "err", err)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return
	}
	var follow []*events.ScanFollowUp
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		res, err := sc.ScanLibrary(ctx, id)
		if errors.Is(err, httpapi.ErrScanRunning) { // started from the admin API; that scan records itself
			l.Info("library already being scanned; skipped", "library", id)
			continue
		}
		if ev != nil {
			f, evErr := ev.RecordScan(ctx, id, start, res, err)
			if evErr != nil {
				l.Warn("writing scan events failed", "library", id, "err", evErr)
			}
			follow = append(follow, f)
		}
		if err != nil {
			switch {
			case ctx.Err() != nil: // the server is stopping
				return
			case errors.Is(err, context.Canceled): // stopped via the admin API
				l.Info("scan stopped", "library", id)
			default:
				l.Warn("scan failed", "library", id, "err", err)
			}
			continue
		}
		l.Info("scan done", "library", id, "added", res.Added, "updated", res.Updated,
			"removed", res.Removed, "problems", res.Problems)
	}
	if ctx.Err() != nil {
		return
	}
	enrich(ctx, m, l)
	if ctx.Err() != nil {
		return
	}
	if r, ok := sc.(ratingRefetchResumer); ok {
		r.ResumeRatingRefetch()
	}
	// After the enrichment, so titles TMDB could not match count too.
	for _, f := range follow {
		if err := ev.RecordUnrecognized(ctx, f); err != nil {
			l.Warn("writing unrecognized events failed", "err", err)
		}
	}
}

// enrich matches new items with TMDB and then looks up age ratings.
func enrich(ctx context.Context, m enricher, l *slog.Logger) {
	res, err := m.EnrichPending(ctx, false)
	if err != nil {
		switch {
		case errors.Is(err, tmdb.ErrNoKey):
			l.Info("no TMDB key: movies and series are not recognised")
		case ctx.Err() == nil:
			l.Warn("TMDB enrichment failed", "err", err)
		}
		return
	}
	l.Info("TMDB enrichment done", "matched", res.Matched, "notFound", res.NotFound,
		"failed", res.Failed, "episodes", res.Episodes)
	n, err := m.BackfillRatings(ctx, tmdb.BackfillLimit)
	if err != nil {
		if ctx.Err() == nil {
			l.Warn("looking up age ratings failed", "err", err)
		}
		return
	}
	if n > 0 {
		l.Info("age ratings looked up", "items", n)
	}
}

// scanLoop scans right away and then every interval, until ctx is done.
func scanLoop(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, ev *events.Log, interval time.Duration, l *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		scanAll(ctx, d, sc, m, ev, l)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// healthcheck requests GET <base>/admin/api/v1/setup; nil on status 200.
func healthcheck(base string) error {
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(base + "/admin/api/v1/setup")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// portInUseError says which server could not get its port and which
// environment variable changes it.
type portInUseError struct {
	Server string // "admin screen" or "TV API"
	Port   int
	Env    string
	hint   string
	err    error
}

func (e *portInUseError) Error() string {
	return fmt.Sprintf("%s port %d is already in use by another program (%sanother Yomi?) — set %s to a free port",
		e.Server, e.Port, e.hint, e.Env)
}

func (e *portInUseError) Unwrap() error { return e.err }

// serveError turns a listen failure of the "tv" or "admin" server into a
// clear message when the port is taken; other errors keep their form.
func serveError(name string, port int, err error) error {
	if errors.Is(err, syscall.EADDRINUSE) {
		if name == "admin" {
			return &portInUseError{Server: "admin screen", Port: port, Env: "YOMI_HTTP_PORT",
				hint: "Jellyfin or Emby use 8096; ", err: err}
		}
		return &portInUseError{Server: "TV API", Port: port, Env: "YOMI_HTTPS_PORT", err: err}
	}
	return fmt.Errorf("%s server on :%d: %w", name, port, err)
}

// variantBackfillDelay lets the startup scan and hardware test go first.
var variantBackfillDelay = 2 * time.Minute

type variantBackfiller interface {
	BackfillImageVariants(ctx context.Context) (int, error)
}

// backfillImageVariants makes the resized WebP versions of existing images
// once (tmdb.Matcher.BackfillImageVariants), after variantBackfillDelay.
func backfillImageVariants(ctx context.Context, b variantBackfiller, l *slog.Logger) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(variantBackfillDelay):
	}
	n, err := b.BackfillImageVariants(ctx)
	switch {
	case err != nil && ctx.Err() == nil:
		l.Warn("making resized versions of existing images failed; the originals are served instead, tried again at the next start", "err", err)
	case n > 0:
		l.Info("resized versions of existing images made", "images", n)
	}
}
