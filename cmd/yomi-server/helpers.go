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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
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

// refetchResumer is implemented by httpapi.API: it continues unfinished
// re-fetches (of age ratings and of texts) in the background.
type refetchResumer interface {
	ResumeRefetches()
}

// subtitleQueuer is implemented by httpapi.API: it queues the movies and
// episodes added since the last call for a subtitle search right away.
type subtitleQueuer interface {
	QueueNewSubtitles(ctx context.Context)
}

var _ subtitleQueuer = (*httpapi.API)(nil)

// versionMerger is implemented by httpapi.API: it merges movies with the
// same TMDB match into one movie with versions, with events.
type versionMerger interface {
	MergeVersions(ctx context.Context, item int64) map[int64]int64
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
	scanDue(ctx, d, sc, m, ev, l, nil)
}

// scanDue scans the libraries due reports true for (nil: all) and then
// enriches and runs the follow-ups, also when none was due; it returns the
// ids it scanned (not the busy ones). onDone is as for scanLibraries.
func scanDue(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, ev *events.Log, l *slog.Logger, due func(id int64) bool,
	onDone ...func(id int64, res scan.Result)) []int64 {
	if ctx.Err() != nil {
		return nil
	}
	rows, err := d.QueryContext(ctx, `SELECT id FROM libraries ORDER BY id`)
	if err != nil {
		l.Warn("reading libraries failed", "err", err)
		return nil
	}
	var all, ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			l.Warn("reading libraries failed", "err", err)
			return nil
		}
		all = append(all, id)
		if due == nil || due(id) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(all) == 0 {
		return nil
	}
	busy := scanLibraries(ctx, sc, m, ev, ids, l, true, onDone...)
	return slices.DeleteFunc(ids, func(id int64) bool { return slices.Contains(busy, id) })
}

// scanLibraries scans ids one after the other, then enriches with TMDB and
// runs the follow-ups (as scanAll does); it returns the ids skipped because
// they were already being scanned. Unless always is set, nothing is
// enriched when no library was scanned (all were busy). onDone, when
// given, gets the result of each library scanned without an error.
func scanLibraries(ctx context.Context, sc libraryScanner, m enricher, ev *events.Log, ids []int64, l *slog.Logger, always bool,
	onDone ...func(id int64, res scan.Result)) (busy []int64) {
	var follow []*events.ScanFollowUp
	scanned := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return busy
		}
		start := time.Now()
		res, err := sc.ScanLibrary(ctx, id)
		if errors.Is(err, httpapi.ErrScanRunning) { // started from the admin API; that scan records itself
			l.Info("library already being scanned; skipped", "library", id)
			busy = append(busy, id)
			continue
		}
		scanned++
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
				return busy
			case errors.Is(err, context.Canceled): // stopped via the admin API
				l.Info("scan stopped", "library", id)
			default:
				l.Warn("scan failed", "library", id, "err", err)
			}
			continue
		}
		l.Info("scan done", "library", id, "added", res.Added, "updated", res.Updated,
			"removed", res.Removed, "problems", res.Problems)
		for _, f := range onDone {
			f(id, res)
		}
	}
	if (scanned == 0 && !always) || ctx.Err() != nil {
		return busy
	}
	enrich(ctx, m, l)
	if ctx.Err() != nil {
		return busy
	}
	if r, ok := sc.(refetchResumer); ok {
		r.ResumeRefetches()
	}
	if mv, ok := sc.(versionMerger); ok {
		mv.MergeVersions(ctx, 0)
	}
	// After the enrichment: the search needs the TMDB match.
	if q, ok := sc.(subtitleQueuer); ok {
		q.QueueNewSubtitles(ctx)
	}
	// After the enrichment, so titles TMDB could not match count too.
	for _, f := range follow {
		if err := ev.RecordUnrecognized(ctx, f); err != nil {
			l.Warn("writing unrecognized events failed", "err", err)
		}
	}
	return busy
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

// scanLoop scans right away and then every interval, until ctx is done. A
// library the watcher covers (covered; nil: none) gets its full scan only
// once per fullEvery, as a safety net: the watcher already scans it after a
// change, and walking every folder every 15 minutes kept the disks of an
// Unraid array busy. When that safety-net scan finds changes, the watcher
// missed them: the library is then scanned every interval again until the
// server restarts. TMDB enrichment and the follow-ups run every interval.
func scanLoop(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, ev *events.Log, interval, fullEvery time.Duration,
	covered func(id int64) bool, l *slog.Logger) {
	last := map[int64]time.Time{}
	distrust := map[int64]bool{}
	trusted := func(id int64) bool { return covered != nil && covered(id) && !distrust[id] }
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		now := time.Now()
		missed := func(id int64, res scan.Result) {
			if !last[id].IsZero() && trusted(id) && res.Added+res.Updated+res.Removed > 0 {
				distrust[id] = true
				l.Warn("the library watcher missed changes; this library is scanned every 15 minutes again", "library", id,
					"added", res.Added, "updated", res.Updated, "removed", res.Removed)
			}
		}
		for _, id := range scanDue(ctx, d, sc, m, ev, l, func(id int64) bool {
			return !trusted(id) || now.Sub(last[id]) >= fullEvery
		}, missed) {
			last[id] = now
		}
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

// portInUseError says which port could not be opened; YOMI_PORT changes it.
type portInUseError struct {
	Port int
	err  error
}

func (e *portInUseError) Error() string {
	return fmt.Sprintf("port %d is already in use by another program (Jellyfin or Emby use 8096; another Yomi?) — set YOMI_PORT to a free port",
		e.Port)
}

func (e *portInUseError) Unwrap() error { return e.err }

// serveError turns a failure to listen or serve on port into a clear
// message when the port is taken; other errors keep their form.
func serveError(port int, err error) error {
	if errors.Is(err, syscall.EADDRINUSE) {
		return &portInUseError{Port: port, err: err}
	}
	return fmt.Errorf("server on :%d: %w", port, err)
}

// relayTransport fetches a YouTube trailer's playlists and segments: a
// stalled answer ends, a long segment download does not (no total timeout).
func relayTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 20 * time.Second
	return t
}
