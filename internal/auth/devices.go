// Package auth regelt het koppelen van tv's (apparaattokens), het kiezen
// van een profiel (sessietokens, optionele pincode) en de middleware die
// verzoeken op de tv-API authenticeert.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/flowan/yomi-connect/protocol"
)

const (
	codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	codeLen      = 6
	codeTTL      = 10 * time.Minute

	exchangeLimit = 10 // pogingen per IP per venster
	pinLimit      = 5  // foute pincodes per apparaat per venster
	limitWindow   = time.Minute

	usedCodeKeep = time.Hour // gebruikte codes bewaren na verlopen

	lastSeenEvery = time.Minute
	maxNameRunes  = 64

	devicePrefix  = "yd_"
	sessionPrefix = "ys_"
)

var (
	// ErrInvalidCode is de enige fout voor een onbekende, niet-goedgekeurde,
	// verlopen of al gebruikte koppelcode; de oorzaak wordt niet verraden.
	ErrInvalidCode = errors.New("ongeldige of verlopen koppelcode")
	// ErrTooManyAttempts: te veel pogingen binnen een minuut.
	ErrTooManyAttempts = errors.New("te veel pogingen, probeer het over een minuut opnieuw")
	// ErrInvalidToken: token onbekend, van het verkeerde soort of ingetrokken.
	ErrInvalidToken = errors.New("ongeldig token")
	// ErrCodeNotApprovable: Approve op een code die niet (meer) goed te keuren is.
	ErrCodeNotApprovable = errors.New("onbekende of verlopen koppelcode")
)

// Service beheert apparaten, koppelcodes, profielsessies en pincodes.
type Service struct {
	db  *sql.DB
	now func() time.Time

	exchangeTries *limiter // per IP
	pinFailures   *limiter // per apparaat
}

// New maakt een Service. now is de klok (time.Now in productie).
func New(db *sql.DB, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		db:            db,
		now:           now,
		exchangeTries: newLimiter(),
		pinFailures:   newLimiter(),
	}
}

// RequestLocalCode maakt een lokale koppelcode (10 minuten geldig) die de
// beheerder moet goedkeuren voordat de tv hem kan inruilen.
func (s *Service) RequestLocalCode(ctx context.Context, deviceName string) (string, time.Time, error) {
	now := s.now()
	exp := now.Add(codeTTL)
	if err := s.purgeExpired(ctx, now); err != nil {
		return "", time.Time{}, err
	}
	for range 5 {
		code, err := newCode()
		if err != nil {
			return "", time.Time{}, err
		}
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO pairing_codes(code, source, device_name, expires_at) VALUES(?, 'lokaal', ?, ?)
			 ON CONFLICT(code) DO NOTHING`,
			code, cleanName(deviceName), exp.Unix())
		if err != nil {
			return "", time.Time{}, fmt.Errorf("koppelcode opslaan: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return code, exp, nil
		}
	}
	return "", time.Time{}, errors.New("geen vrije koppelcode gevonden")
}

// Approve keurt een lokale, nog geldige koppelcode goed.
func (s *Service) Approve(ctx context.Context, code string) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrCodeNotApprovable
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE pairing_codes SET approved = 1
		 WHERE code = ? AND source = 'lokaal' AND used = 0 AND expires_at > ?`,
		c, s.now().Unix())
	if err != nil {
		return fmt.Errorf("koppelcode goedkeuren: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrCodeNotApprovable
	}
	return nil
}

// RecordConnectClaim legt vast dat de server code bij Yomi Connect heeft
// geclaimd. De code is daarmee goedgekeurd; geldig tot expires, maximaal
// 10 minuten.
func (s *Service) RecordConnectClaim(ctx context.Context, code string, expires time.Time) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return errors.New("ongeldige koppelcode")
	}
	now := s.now()
	if limit := now.Add(codeTTL); expires.After(limit) {
		expires = limit
	}
	if !expires.After(now) {
		return errors.New("koppelcode is al verlopen")
	}
	if err := s.purgeExpired(ctx, now); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO pairing_codes(code, source, expires_at, approved) VALUES(?, 'connect', ?, 1)
		 ON CONFLICT(code) DO UPDATE SET expires_at = excluded.expires_at
		 WHERE pairing_codes.source = 'connect' AND pairing_codes.used = 0`,
		c, expires.Unix())
	if err != nil {
		return fmt.Errorf("koppelcode opslaan: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("koppelcode is al in gebruik")
	}
	return nil
}

// Exchange ruilt een goedgekeurde, geldige en ongebruikte koppelcode in
// voor een apparaattoken. Per IP zijn 10 pogingen per minuut toegestaan.
// deviceName mag leeg zijn; dan geldt de naam van de code.
func (s *Service) Exchange(ctx context.Context, code, deviceName, clientIP string) (string, error) {
	now := s.now()
	if !s.exchangeTries.hit(clientIP, exchangeLimit, now) {
		return "", ErrTooManyAttempts
	}
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return "", ErrInvalidCode
	}
	token, hash, err := newToken(devicePrefix)
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var codeName string
	err = tx.QueryRowContext(ctx,
		`SELECT device_name FROM pairing_codes
		 WHERE code = ? AND approved = 1 AND used = 0 AND device_id IS NULL AND expires_at > ?`,
		c, now.Unix()).Scan(&codeName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidCode
	}
	if err != nil {
		return "", fmt.Errorf("koppelcode opzoeken: %w", err)
	}
	name := cleanName(deviceName)
	if name == "" {
		name = codeName
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO devices(name, token_hash, created_at, last_seen) VALUES(?, ?, ?, ?)`,
		name, hash, now.Unix(), now.Unix())
	if err != nil {
		return "", fmt.Errorf("apparaat opslaan: %w", err)
	}
	devID, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	res, err = tx.ExecContext(ctx,
		`UPDATE pairing_codes SET used = 1, device_id = ? WHERE code = ? AND used = 0`, devID, c)
	if err != nil {
		return "", fmt.Errorf("koppelcode afboeken: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", ErrInvalidCode
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

// RemoveDevice verwijdert een apparaat; zijn apparaat- en sessietokens
// werken direct niet meer.
func (s *Service) RemoveDevice(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id); err != nil {
		return fmt.Errorf("apparaat verwijderen: %w", err)
	}
	return nil
}

// purgeExpired ruimt verlopen, ongebruikte codes op, en gebruikte codes
// een uur na verlopen (zodat Connect een code opnieuw kan uitgeven).
func (s *Service) purgeExpired(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM pairing_codes WHERE (used = 0 AND expires_at <= ?) OR expires_at <= ?`,
		now.Unix(), now.Add(-usedCodeKeep).Unix()); err != nil {
		return fmt.Errorf("koppelcodes opruimen: %w", err)
	}
	return nil
}

func newCode() (string, error) {
	var b [codeLen]byte
	out := make([]byte, codeLen)
	// Afwijzingsbemonstering: geen modulo-scheefheid.
	max := byte(256 - 256%len(codeAlphabet))
	for i := 0; i < codeLen; {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		for _, v := range b {
			if v >= max || i == codeLen {
				continue
			}
			out[i] = codeAlphabet[int(v)%len(codeAlphabet)]
			i++
		}
	}
	return string(out), nil
}

// newToken geeft prefix + 32 random bytes (base64url zonder opvulling) en
// de sha256-hex die in de database komt.
func newToken(prefix string) (token, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(b[:])
	return token, hashToken(token), nil
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func cleanName(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if utf8.RuneCountInString(s) > maxNameRunes {
		s = string([]rune(s)[:maxNameRunes])
	}
	return s
}

// limiter telt gebeurtenissen per sleutel in vaste vensters van een minuut.
type limiter struct {
	mu sync.Mutex
	m  map[string]window
}

type window struct {
	start    time.Time
	n        int
	inflight int // gereserveerde, nog lopende pogingen (zie reserve)
}

func newLimiter() *limiter { return &limiter{m: map[string]window{}} }

// hit telt een poging en meldt of die binnen limit valt.
func (l *limiter) hit(key string, limit int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	w := l.m[key]
	if now.Sub(w.start) >= limitWindow {
		w = window{start: now}
	}
	w.n++
	l.m[key] = w
	return w.n <= limit
}

// reserve reserveert atomair een poging voor key: geweigerd als de
// getelde pogingen plus de nog lopende al op limit staan. Elke geslaagde
// reserve moet met finish worden afgesloten.
func (l *limiter) reserve(key string, limit int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	w := l.m[key]
	if now.Sub(w.start) >= limitWindow {
		w = window{start: now, inflight: w.inflight}
	}
	if w.n+w.inflight >= limit {
		l.m[key] = w
		return false
	}
	w.inflight++
	l.m[key] = w
	return true
}

// finish sluit een reservering af; count telt de poging mee (mislukt).
func (l *limiter) finish(key string, count bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.m[key]
	if w.inflight > 0 {
		w.inflight--
	}
	if now.Sub(w.start) >= limitWindow {
		w = window{start: now, inflight: w.inflight}
	}
	if count {
		w.n++
	}
	l.m[key] = w
}

// prune houdt de kaart klein; alleen bij veel sleutels.
func (l *limiter) prune(now time.Time) {
	if len(l.m) < 1024 {
		return
	}
	for k, w := range l.m {
		if now.Sub(w.start) >= limitWindow && w.inflight == 0 {
			delete(l.m, k)
		}
	}
}
