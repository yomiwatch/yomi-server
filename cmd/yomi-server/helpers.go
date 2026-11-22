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
	"time"

	"github.com/flowan/yomi-connect/protocol"
	"github.com/flowan/yomi-server/internal/connect"
	"github.com/flowan/yomi-server/internal/scan"
	"github.com/flowan/yomi-server/internal/tmdb"
)

// secretPathRe vindt paden met een token erin: streams en ondertitels.
var secretPathRe = regexp.MustCompile(`/api/v1/(stream|subtitles)/\S*`)

// redactPath verbergt alles na /api/v1/stream/ en /api/v1/subtitles/, zodat
// tokens in die paden nooit in het logboek komen.
func redactPath(s string) string {
	return secretPathRe.ReplaceAllString(s, "/api/v1/$1/[verborgen]")
}

// serverErrorLog is de ErrorLog voor een http.Server: meldingen gaan naar
// slog, met verborgen tokenpaden.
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
	// Afgebroken handshakes (scanners, tv's die opnieuw verbinden) zijn ruis.
	if strings.HasPrefix(msg, "http: TLS handshake error") {
		level = slog.LevelDebug
	}
	w.l.Log(context.Background(), level, "http-server", "server", w.server, "melding", msg)
	return len(p), nil
}

// transcodeDirError maakt de fout van play.NewManager duidelijker. play
// noemt de map al zelf (en zegt "kies een lege map" bij een vreemde map);
// bij ontbrekende schrijfrechten wijzen we op PUID/PGID.
func transcodeDirError(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (geen schrijfrechten; controleer PUID/PGID en de eigenaar van de map)", err)
	}
	return err
}

// effectiveCustomURL geeft het eigen adres: YOMI_CUSTOM_URL (al gecontroleerd
// door config.Load) wint, anders de instelling custom_url uit de database.
// Een ongeldige instelling geeft "" en een fout (om te melden).
func effectiveCustomURL(ctx context.Context, d *sql.DB, env string) (string, error) {
	if env != "" {
		return env, nil
	}
	var u string
	err := d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'custom_url'`).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("instelling custom_url lezen: %w", err)
	}
	u = strings.TrimSpace(u)
	if u == "" {
		return "", nil
	}
	if err := protocol.ValidCustomURL(u, connect.Zone); err != nil {
		return "", fmt.Errorf("eigen adres %q uit de instellingen is ongeldig: %v", u, err)
	}
	return u, nil
}

var dockerBridgeNet = netip.MustParsePrefix("172.16.0.0/12")

// dockerBridgeWarning meldt of de server waarschijnlijk een onbereikbaar
// Docker-bridge-adres (172.16.0.0/12) aan Yomi Connect doorgeeft: in Docker,
// zonder YOMI_ADVERTISE_IP en zonder eigen adres. Vond DetectLANIP geen
// adres (detectErr), dan is er ook niets bruikbaars om door te geven.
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

// libraryScanner en enricher zijn de delen van scan.Scanner en tmdb.Matcher
// die de scanlus gebruikt.
type libraryScanner interface {
	ScanLibrary(ctx context.Context, libraryID int64) (scan.Result, error)
}

type enricher interface {
	EnrichPending(ctx context.Context, force bool) (tmdb.EnrichResult, error)
}

// scanAll scant alle bibliotheken na elkaar en verrijkt daarna met TMDB.
// scan.Scanner laat maar één scan tegelijk lopen, dus een scan vanuit de
// beheer-API wacht op deze ronde (en omgekeerd).
func scanAll(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, l *slog.Logger) {
	if ctx.Err() != nil {
		return
	}
	rows, err := d.QueryContext(ctx, `SELECT id FROM libraries ORDER BY id`)
	if err != nil {
		l.Warn("bibliotheken lezen mislukt", "err", err)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			l.Warn("bibliotheken lezen mislukt", "err", err)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		res, err := sc.ScanLibrary(ctx, id)
		if err != nil {
			l.Warn("scan mislukt", "bibliotheek", id, "err", err)
			continue
		}
		l.Info("scan klaar", "bibliotheek", id, "nieuw", res.Added, "bijgewerkt", res.Updated,
			"verwijderd", res.Removed, "problemen", res.Problems)
	}
	if ctx.Err() != nil {
		return
	}
	res, err := m.EnrichPending(ctx, false)
	if err != nil {
		switch {
		case errors.Is(err, tmdb.ErrNoKey):
			l.Info("geen TMDB-sleutel: films en series worden niet herkend")
		case ctx.Err() == nil:
			l.Warn("TMDB-verrijking mislukt", "err", err)
		}
		return
	}
	l.Info("TMDB-verrijking klaar", "gekoppeld", res.Matched, "nietHerkend", res.NotFound,
		"mislukt", res.Failed, "afleveringen", res.Episodes)
}

// scanLoop scant meteen en daarna elke interval, tot ctx klaar is.
func scanLoop(ctx context.Context, d *sql.DB, sc libraryScanner, m enricher, interval time.Duration, l *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		scanAll(ctx, d, sc, m, l)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// healthcheck vraagt GET <base>/admin/api/v1/setup op; nil bij status 200.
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
