// Package auth handles pairing TVs (device tokens), choosing a profile
// (session tokens, optional PIN) and the middleware that authenticates
// requests on the TV API.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	yomidb "github.com/yomiwatch/yomi-server/internal/db"
)

const (
	codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	codeLen      = 6
	codeTTL      = 10 * time.Minute

	exchangeLimit = 10 // attempts per IP per window
	pinLimit      = 5  // wrong PINs per device per window
	limitWindow   = time.Minute

	// exchangeGlobalFailures: failed exchanges per window from all IPs
	// together, so many addresses cannot each guess exchangeLimit codes.
	exchangeGlobalFailures = 60
	exchangeAllKey         = "*" // the one key in exchangeFailures

	usedCodeKeep = time.Hour // keep used codes this long after expiry

	lastSeenEvery = time.Minute
	// sessionIdle: a session token unused for this long is no longer valid.
	// The TV app keeps it only in memory, so this only means choosing the
	// profile (and entering its PIN) again after a long pause.
	sessionIdle = 12 * time.Hour
	// tvIdle: a TV's device token unused for this long no longer works,
	// so a token left on an old or lost TV does not stay valid for ever;
	// the TV has to be paired again.
	tvIdle       = 180 * 24 * time.Hour
	maxNameRunes = 64

	devicePrefix  = "yd_"
	sessionPrefix = "ys_"
)

var (
	// ErrInvalidCode is the only error for an unknown, unapproved, expired
	// or already used pairing code; the cause is not revealed.
	ErrInvalidCode = errors.New("invalid or expired pairing code")
	// ErrTooManyAttempts: too many attempts within a minute.
	ErrTooManyAttempts = errors.New("too many attempts, try again in a minute")
	// ErrInvalidToken: token unknown, of the wrong kind or revoked.
	ErrInvalidToken = errors.New("invalid token")
	// ErrPasswordChangeRequired: the user cookie is valid, but its user
	// must change a temporary password first (403 password_change_required).
	ErrPasswordChangeRequired = errors.New("password change required")
	// ErrCodeNotApprovable: Approve on a code that cannot be approved (any more).
	ErrCodeNotApprovable = errors.New("unknown or expired pairing code")
	// ErrCodeAlreadyApproved: ApprovePending on a local code that is
	// already approved (by an administrator or another user).
	ErrCodeAlreadyApproved = errors.New("pairing code is already approved")
	// ErrCodeExpired: RecordConnectClaim with a code that has already expired.
	ErrCodeExpired = errors.New("pairing code has already expired")
	// ErrCodeInUse: RecordConnectClaim with a code that is already in use.
	ErrCodeInUse = errors.New("pairing code is already in use")
	// ErrInvalidSecretHash: a pairing secret hash that is not base64url
	// (no padding) of 32 bytes.
	ErrInvalidSecretHash = errors.New("secretHash must be base64url (no padding) of a SHA-256 hash")
	// ErrUnknownDevice: MoveDevice on a device that does not exist (or is
	// not a TV).
	ErrUnknownDevice = errors.New("unknown device")
	// ErrDeviceLocked: the device is locked to a profile and cannot move
	// to another household.
	ErrDeviceLocked = errors.New("device is locked to a profile")
)

// Service manages devices, pairing codes, profile sessions and PINs.
type Service struct {
	db *sql.DB
	rd *sql.DB // token lookups; db unless SetReader
	// touch writes last_seen in the background (see db.Toucher).
	touch *yomidb.Toucher
	now   func() time.Time

	exchangeTries    *limiter // per IP
	exchangeFailures *limiter // failed exchanges, all IPs (exchangeAllKey)
	pinFailures      *limiter // per device

	// cookieLookup turns a user cookie into its browser device (see
	// SetCookieLookup); nil: the cookie is not accepted.
	cookieLookup func(ctx context.Context, token string) (Device, error)
	// userBearerLookup turns a user session token sent as bearer into its
	// device (see SetUserBearerLookup); nil: not accepted.
	userBearerLookup func(ctx context.Context, token string) (Device, error)
	// cookieName gives the user cookie's name for a request (see
	// SetCookieName); nil: SecureUserCookie.
	cookieName func(r *http.Request) string
	// browserEnd removes a browser device (see SetBrowserEnd); nil: only
	// the row.
	browserEnd func(ctx context.Context, deviceID int64) error
}

// New creates a Service. now is the clock (time.Now in production).
func New(db *sql.DB, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		db:               db,
		rd:               db,
		touch:            yomidb.NewToucher(db, nil),
		now:              now,
		exchangeTries:    newLimiter(),
		exchangeFailures: newLimiter(),
		pinFailures:      newLimiter(),
	}
}

// WaitTouches waits until the background last_seen updates are done.
func (s *Service) WaitTouches() { s.touch.Wait() }

// SetReader makes the service look up tokens read through r (read-only connections, see
// db.OpenReader), so its reads do not wait behind the single writer
// connection. nil keeps reading through the writer.
func (s *Service) SetReader(r *sql.DB) {
	if r != nil {
		s.rd = r
	}
}

// RequestLocalCode creates a local pairing code (valid for 10 minutes) that
// the administrator must approve before the TV can exchange it. secretHash
// (see SecretHash) binds the code to the TV that requested it: Exchange
// then requires the secret. Empty: the code is not bound (older TVs).
func (s *Service) RequestLocalCode(ctx context.Context, deviceName, secretHash string) (string, time.Time, error) {
	if !validSecretHash(secretHash) {
		return "", time.Time{}, ErrInvalidSecretHash
	}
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
			`INSERT INTO pairing_codes(code, source, device_name, expires_at, secret_hash) VALUES(?, 'local', ?, ?, ?)
			 ON CONFLICT(code) DO NOTHING`,
			code, cleanName(deviceName), exp.Unix(), nullable(secretHash))
		if err != nil {
			return "", time.Time{}, fmt.Errorf("store pairing code: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return code, exp, nil
		}
	}
	return "", time.Time{}, errors.New("no free pairing code found")
}

// PairingTarget says what a TV that exchanges a pairing code becomes.
type PairingTarget struct {
	// HouseholdID is the household the TV joins.
	HouseholdID int64
	// ProfileID locks the TV to that profile of the household; 0: none.
	// The caller checks that the profile belongs to the household; if it
	// no longer does at the exchange, the code is refused.
	ProfileID int64
	// UserID is the user who paired the TV; 0: an administrator.
	UserID int64
}

func (t PairingTarget) args() (household int64, profile, user any) {
	return t.HouseholdID, nullID(t.ProfileID), nullID(t.UserID)
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Approve approves a local pairing code that is still valid; the TV that
// exchanges it becomes t.
func (s *Service) Approve(ctx context.Context, code string, t PairingTarget) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrCodeNotApprovable
	}
	household, profile, user := t.args()
	res, err := s.db.ExecContext(ctx,
		`UPDATE pairing_codes SET approved = 1, household_id = ?, profile_id = ?, claimed_by_user_id = ?
		 WHERE code = ? AND source = 'local' AND used = 0 AND expires_at > ?`,
		household, profile, user, c, s.now().Unix())
	if err != nil {
		return fmt.Errorf("approve pairing code: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrCodeNotApprovable
	}
	return nil
}

// ApprovePending approves a local code that is valid, unused and not yet
// approved; the TV that exchanges it becomes t. An approved one gives
// ErrCodeAlreadyApproved and stays as it is (a user cannot redirect a code
// someone else approved); unknown, expired or used gives
// ErrCodeNotApprovable.
func (s *Service) ApprovePending(ctx context.Context, code string, t PairingTarget) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrCodeNotApprovable
	}
	household, profile, user := t.args()
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE pairing_codes SET approved = 1, household_id = ?, profile_id = ?, claimed_by_user_id = ?
		 WHERE code = ? AND source = 'local' AND used = 0 AND approved = 0 AND expires_at > ?`,
		household, profile, user, c, now)
	if err != nil {
		return fmt.Errorf("approve pairing code: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	var one int
	err = s.db.QueryRowContext(ctx,
		`SELECT 1 FROM pairing_codes WHERE code = ? AND source = 'local' AND used = 0 AND approved = 1 AND expires_at > ?`,
		c, now).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCodeNotApprovable
	}
	if err != nil {
		return fmt.Errorf("look up pairing code: %w", err)
	}
	return ErrCodeAlreadyApproved
}

// RecordConnectClaim records that the server has claimed code at Yomi
// Connect. The code is thereby approved; valid until expires, at most 10
// minutes. The TV that exchanges it becomes t. secretHash is the
// hash the TV gave Yomi Connect when it asked for the code (empty from an
// older TV or Connect); as with RequestLocalCode, Exchange then requires
// the secret.
func (s *Service) RecordConnectClaim(ctx context.Context, code string, expires time.Time, t PairingTarget, secretHash string) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrInvalidCode
	}
	if !validSecretHash(secretHash) {
		return ErrInvalidSecretHash
	}
	now := s.now()
	if limit := now.Add(codeTTL); expires.After(limit) {
		expires = limit
	}
	if !expires.After(now) {
		return ErrCodeExpired
	}
	if err := s.purgeExpired(ctx, now); err != nil {
		return err
	}
	household, profile, user := t.args()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO pairing_codes(code, source, expires_at, approved, household_id, profile_id, claimed_by_user_id, secret_hash)
		 VALUES(?, 'connect', ?, 1, ?, ?, ?, ?)
		 ON CONFLICT(code) DO UPDATE SET expires_at = excluded.expires_at, household_id = excluded.household_id,
		   profile_id = excluded.profile_id, claimed_by_user_id = excluded.claimed_by_user_id, secret_hash = excluded.secret_hash
		 WHERE pairing_codes.source = 'connect' AND pairing_codes.used = 0`,
		c, expires.Unix(), household, profile, user, nullable(secretHash))
	if err != nil {
		return fmt.Errorf("store pairing code: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrCodeInUse
	}
	return nil
}

// Exchange exchanges an approved, valid and unused pairing code for a
// device token. 10 attempts per minute are allowed per client (clientIP:
// the caller's key for it, an IPv6 /64), and 60 failed exchanges per
// minute from all clients together; past either it gives
// ErrTooManyAttempts. deviceName may
// be empty; the code's name is used then. The device joins the code's
// household; a code without one (from before households) joins the
// household with the lowest id. It is locked to the code's profile, if
// any (a profile that has since left the household makes the code
// invalid), and remembers the user who claimed the code. A code bound to a TV (a secret hash was
// given) is only exchanged with that TV's secret; a wrong or missing secret
// gets ErrInvalidCode, like an unknown code, and leaves the code usable.
func (s *Service) Exchange(ctx context.Context, code, deviceName, clientIP, secret string) (string, error) {
	now := s.now()
	if !s.exchangeTries.hit(clientIP, exchangeLimit, now) {
		return "", ErrTooManyAttempts
	}
	// Reserved before the attempt, so concurrent ones cannot pass the cap;
	// counted when the code turns out invalid.
	if !s.exchangeFailures.reserve(exchangeAllKey, exchangeGlobalFailures, now) {
		return "", ErrTooManyAttempts
	}
	failed := true // also when exchange panics, so the reservation ends
	defer func() { s.exchangeFailures.finish(exchangeAllKey, failed, s.now()) }()
	tok, err := s.exchange(ctx, now, code, deviceName, secret)
	failed = errors.Is(err, ErrInvalidCode)
	return tok, err
}

func (s *Service) exchange(ctx context.Context, now time.Time, code, deviceName, secret string) (string, error) {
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
	var household, profile, profileHousehold, user sql.NullInt64
	var secretHash sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT device_name, COALESCE(household_id, (SELECT MIN(id) FROM households)), secret_hash,
		   profile_id, (SELECT household_id FROM profiles WHERE id = pairing_codes.profile_id), claimed_by_user_id
		 FROM pairing_codes
		 WHERE code = ? AND approved = 1 AND used = 0 AND device_id IS NULL AND expires_at > ?`,
		c, now.Unix()).Scan(&codeName, &household, &secretHash, &profile, &profileHousehold, &user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidCode
	}
	if err != nil {
		return "", fmt.Errorf("look up pairing code: %w", err)
	}
	if secretHash.Valid && !secretMatches(secret, secretHash.String) {
		return "", ErrInvalidCode
	}
	if !household.Valid {
		return "", errors.New("no household to pair into")
	}
	// The lock's profile moved to another household since the claim: the
	// TV would not be locked to a profile of its own household.
	if profile.Valid && profileHousehold.Int64 != household.Int64 {
		return "", ErrInvalidCode
	}
	name := cleanName(deviceName)
	if name == "" {
		name = codeName
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO devices(name, token_hash, created_at, last_seen, household_id, locked_profile_id, paired_by_user_id)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		name, hash, now.Unix(), now.Unix(), household.Int64, profile, user)
	if err != nil {
		return "", fmt.Errorf("store device: %w", err)
	}
	devID, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	res, err = tx.ExecContext(ctx,
		`UPDATE pairing_codes SET used = 1, device_id = ? WHERE code = ? AND used = 0`, devID, c)
	if err != nil {
		return "", fmt.Errorf("mark pairing code used: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", ErrInvalidCode
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

// RemoveDevice removes a device; its device and session tokens stop
// working immediately.
func (s *Service) RemoveDevice(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove device: %w", err)
	}
	return nil
}

// MoveDevice moves a device to householdID. Session tokens on the device
// for profiles outside that household are revoked at once; the TV keeps
// its device token and can choose a profile of its new household. A device
// locked to a profile cannot move (ErrDeviceLocked); "moving" it to its own
// household is a no-op.
func (s *Service) MoveDevice(ctx context.Context, deviceID, householdID int64) error {
	return s.UpdateDevice(ctx, deviceID, DeviceUpdate{HouseholdID: &householdID})
}

// LockDevice locks a device to one profile of its household, or unlocks it
// (profileID 0). Session tokens of other profiles on the device are revoked
// at once. A profile of another household is ErrUnknownProfile.
func (s *Service) LockDevice(ctx context.Context, deviceID, profileID int64) error {
	return s.UpdateDevice(ctx, deviceID, DeviceUpdate{LockedProfileID: &profileID})
}

// DeviceUpdate lists the changes of UpdateDevice; nil fields stay.
// LockedProfileID 0 unlocks.
type DeviceUpdate struct {
	Name            *string
	HouseholdID     *int64
	LockedProfileID *int64
}

// UpdateDevice applies all changes to a TV (a browser device is
// ErrUnknownDevice) in one transaction, so a failing step changes nothing: first the name, then an unlock, then the move, then a
// lock (to a profile of the household the device then has).
func (s *Service) UpdateDevice(ctx context.Context, deviceID int64, u DeviceUpdate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var one int
	// Only TVs: a browser device takes household and lock from its user.
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE id = ? AND kind = 'tv'`, deviceID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnknownDevice
	}
	if err != nil {
		return fmt.Errorf("look up device: %w", err)
	}
	if u.Name != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ?`, *u.Name, deviceID); err != nil {
			return fmt.Errorf("rename device: %w", err)
		}
	}
	if u.LockedProfileID != nil && *u.LockedProfileID == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE devices SET locked_profile_id = NULL WHERE id = ?`, deviceID); err != nil {
			return fmt.Errorf("unlock device: %w", err)
		}
	}
	if u.HouseholdID != nil {
		res, err := tx.ExecContext(ctx,
			`UPDATE devices SET household_id = ? WHERE id = ? AND (locked_profile_id IS NULL OR household_id = ?)`,
			*u.HouseholdID, deviceID, *u.HouseholdID)
		if err != nil {
			return fmt.Errorf("move device: %w", err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrDeviceLocked
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM session_tokens WHERE device_id = ?
			 AND profile_id IN (SELECT id FROM profiles WHERE household_id != ?)`, deviceID, *u.HouseholdID); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}
	}
	if u.LockedProfileID != nil && *u.LockedProfileID != 0 {
		p := *u.LockedProfileID
		err := tx.QueryRowContext(ctx,
			`SELECT 1 FROM profiles p JOIN devices d ON d.household_id = p.household_id
			 WHERE p.id = ? AND d.id = ?`, p, deviceID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUnknownProfile
		}
		if err != nil {
			return fmt.Errorf("look up profile: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE devices SET locked_profile_id = ? WHERE id = ?`, p, deviceID); err != nil {
			return fmt.Errorf("lock device: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM session_tokens WHERE device_id = ? AND profile_id != ?`, deviceID, p); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}
	}
	return tx.Commit()
}

// purgeExpired removes expired unused codes, and used codes one hour after
// expiry (so Connect can hand out a code again).
func (s *Service) purgeExpired(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM pairing_codes WHERE (used = 0 AND expires_at <= ?) OR expires_at <= ?`,
		now.Unix(), now.Add(-usedCodeKeep).Unix()); err != nil {
		return fmt.Errorf("purge pairing codes: %w", err)
	}
	return nil
}

func newCode() (string, error) {
	var b [codeLen]byte
	out := make([]byte, codeLen)
	// Rejection sampling: no modulo bias.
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

// newToken returns prefix + 32 random bytes (base64url without padding) and
// the sha256 hex that goes into the database.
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

// limiter counts events per key in fixed one-minute windows.
type limiter struct {
	mu sync.Mutex
	m  map[string]window
}

type window struct {
	start    time.Time
	n        int
	inflight int // reserved attempts still in progress (see reserve)
}

func newLimiter() *limiter { return &limiter{m: map[string]window{}} }

// hit counts an attempt and reports whether it is within limit.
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

// reserve atomically reserves an attempt for key: refused if the counted
// attempts plus the ones in progress already reach limit. Every successful
// reserve must be closed with finish.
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

// finish closes a reservation; count counts the attempt (failed).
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

// prune keeps the map small; only when there are many keys.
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

// maxSecretLen bounds a pairing secret; the TV sends 43 characters.
const maxSecretLen = 256

// SecretHash is the hash a TV sends for its pairing secret: base64url
// without padding of SHA-256 over the secret's bytes.
func SecretHash(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// validSecretHash: empty (not bound), or base64url without padding of 32
// bytes.
func validSecretHash(h string) bool {
	if h == "" {
		return true
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(h)
	return err == nil && len(b) == sha256.Size
}

func secretMatches(secret, hash string) bool {
	if secret == "" || len(secret) > maxSecretLen {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(SecretHash(secret)), []byte(hash)) == 1
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
