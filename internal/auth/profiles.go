package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/yomiwatch/yomi-server/internal/kdf"
)

const (
	defaultPINIterations = 600000
	pinSaltLen           = 16
	pinKeyLen            = 32
)

// pinIterations is the number of PBKDF2 iterations; only tests lower it.
var pinIterations = defaultPINIterations

var (
	// ErrWrongPIN: PIN missing or incorrect.
	ErrWrongPIN = errors.New("incorrect PIN")
	// ErrUnknownProfile: profile does not exist (or, for SelectProfile,
	// belongs to another household than the device).
	ErrUnknownProfile = errors.New("unknown profile")
	// ErrProfileLocked: the device is locked to another profile.
	ErrProfileLocked = errors.New("this device is locked to another profile")
	// ErrProfileHasDependents: the profile has a device locked to it or a
	// user tied to it, so it cannot move to another household.
	ErrProfileHasDependents = errors.New("a device is locked to the profile or a user is tied to it")
	// ErrInvalidPIN: a PIN consists of exactly 4 digits.
	ErrInvalidPIN = errors.New("PIN must be 4 digits")
	// ErrPINLocked: a wrong PIN that locked the profile on this device for
	// a while (every pinLockEvery wrong PINs). It is an ErrWrongPIN too.
	ErrPINLocked = fmt.Errorf("%w; too many wrong PINs, locked for a while", ErrWrongPIN)
)

const (
	// pinLockEvery wrong PINs in a row (per device and profile) lock the
	// profile on that device: the first time for a minute, then each time
	// twice as long, at most maxPINLock.
	pinLockEvery = 5
	maxPINLock   = 24 * time.Hour
)

// pinLockFor is the lock after failures wrong PINs in a row (a multiple of
// pinLockEvery).
func pinLockFor(failures int) time.Duration {
	n := failures/pinLockEvery - 1
	if n < 0 {
		n = 0
	}
	if n >= 11 { // 2^11 minutes is more than a day
		return maxPINLock
	}
	return min(time.Minute<<n, maxPINLock)
}

// constantTimeEqual is a variable so tests can check that the comparison
// is timing-safe.
var constantTimeEqual = subtle.ConstantTimeCompare

func validPIN(pin string) bool {
	if len(pin) != 4 {
		return false
	}
	for i := 0; i < len(pin); i++ {
		if pin[i] < '0' || pin[i] > '9' {
			return false
		}
	}
	return true
}

func derivePIN(pin string, salt []byte) ([]byte, error) {
	return kdf.Key(pin, salt, pinIterations, pinKeyLen)
}

// SetPIN sets a profile's PIN (4 digits) and revokes that profile's
// existing sessions.
func (s *Service) SetPIN(ctx context.Context, profileID int64, pin string) error {
	if !validPIN(pin) {
		return ErrInvalidPIN
	}
	salt := make([]byte, pinSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := derivePIN(pin, salt)
	if err != nil {
		return err
	}
	return s.setPINColumns(ctx, profileID, hash, salt)
}

// ClearPIN removes a profile's PIN and revokes that profile's existing
// sessions.
func (s *Service) ClearPIN(ctx context.Context, profileID int64) error {
	return s.setPINColumns(ctx, profileID, nil, nil)
}

// SelectProfile selects a profile on a device and returns a session token.
// If the profile has a PIN, pin must match. After 5 wrong attempts within a
// minute the device refuses every attempt (including the correct one) until
// the window has passed. On top of that, every pinLockEvery wrong PINs in a
// row lock the profile on that device for longer (see pinLockFor; the
// locking attempt returns ErrPINLocked), also across restarts; the right
// PIN or a new PIN resets the count. A browser device counts for its user
// instead: all browsers of the user share the count, and signing out and
// in again (a new device) does not reset it. A profile of another
// household than the device is treated as unknown. A device locked to a
// profile refuses every other profile with ErrProfileLocked; the PIN of
// the locked profile is still asked.
func (s *Service) SelectProfile(ctx context.Context, deviceID, profileID int64, pin string) (string, error) {
	f, err := s.pinCounterOf(ctx, deviceID)
	if err != nil {
		return "", err
	}
	key := f.key
	// Reserve the attempt before the (slow) derivation, so concurrent
	// attempts cannot bypass the limit.
	if !s.pinFailures.reserve(key, pinLimit, s.now()) {
		return "", ErrTooManyAttempts
	}
	failed := false
	defer func() { s.pinFailures.finish(key, failed, s.now()) }()

	var hash, salt []byte
	var locked int64
	err = s.db.QueryRowContext(ctx,
		`SELECT p.pin_hash, p.pin_salt, COALESCE(d.locked_profile_id, 0)
		 FROM profiles p JOIN devices d ON d.household_id = p.household_id
		 WHERE p.id = ? AND d.id = ?`, profileID, deviceID).Scan(&hash, &salt, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnknownProfile
	}
	if err != nil {
		return "", fmt.Errorf("look up profile: %w", err)
	}
	if locked != 0 && locked != profileID {
		return "", ErrProfileLocked
	}
	if hash != nil {
		var failures int
		var lockedUntil int64
		err := s.db.QueryRowContext(ctx,
			`SELECT failures, locked_until FROM `+f.table+` WHERE `+f.column+` = ? AND profile_id = ?`,
			f.id, profileID).Scan(&failures, &lockedUntil)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("look up PIN failures: %w", err)
		}
		if s.now().Unix() < lockedUntil {
			return "", ErrTooManyAttempts
		}
		ok := false
		if validPIN(pin) {
			got, err := derivePIN(pin, salt)
			if err != nil {
				return "", err
			}
			ok = constantTimeEqual(got, hash) == 1
		}
		if !ok {
			failed = true
			failures++
			wrong := ErrWrongPIN
			if failures%pinLockEvery == 0 {
				lockedUntil = s.now().Add(pinLockFor(failures)).Unix()
				wrong = ErrPINLocked
			}
			if _, err := s.db.ExecContext(ctx,
				`INSERT INTO `+f.table+`(`+f.column+`, profile_id, failures, locked_until) VALUES(?, ?, ?, ?)
				 ON CONFLICT(`+f.column+`, profile_id) DO UPDATE SET failures = excluded.failures, locked_until = excluded.locked_until`,
				f.id, profileID, failures, lockedUntil); err != nil {
				return "", fmt.Errorf("store PIN failure: %w", err)
			}
			return "", wrong
		}
		if _, err := s.db.ExecContext(ctx,
			`DELETE FROM `+f.table+` WHERE `+f.column+` = ? AND profile_id = ?`, f.id, profileID); err != nil {
			return "", fmt.Errorf("reset PIN failures: %w", err)
		}
	}
	now := s.now()
	token, th, err := newToken(sessionPrefix)
	if err != nil {
		return "", err
	}
	// Expired sessions are never valid again: purge them here.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM session_tokens WHERE last_seen <= ?`,
		now.Add(-sessionIdle).Unix()); err != nil {
		return "", fmt.Errorf("purge sessions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO session_tokens(token_hash, device_id, profile_id, created_at, last_seen) VALUES(?, ?, ?, ?, ?)`,
		th, deviceID, profileID, now.Unix(), now.Unix()); err != nil {
		return "", fmt.Errorf("store session: %w", err)
	}
	return token, nil
}

// pinCounter says where the wrong PINs of a device are counted: per
// device for a TV, per user for a browser. Every sign-in makes a new
// browser device, so per device a user could reset the count by signing
// in again.
type pinCounter struct {
	key           string // in the pinFailures limiter
	table, column string // the persistent count
	id            int64
}

func (s *Service) pinCounterOf(ctx context.Context, deviceID int64) (pinCounter, error) {
	var user int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(user_id, 0) FROM devices WHERE id = ? AND kind = 'browser'`, deviceID).Scan(&user)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return pinCounter{}, fmt.Errorf("look up device: %w", err)
	}
	if user != 0 {
		return pinCounter{key: "user:" + strconv.FormatInt(user, 10), table: "user_pin_failures", column: "user_id", id: user}, nil
	}
	return pinCounter{key: strconv.FormatInt(deviceID, 10), table: "pin_failures", column: "device_id", id: deviceID}, nil
}

// MoveProfile moves a profile to householdID (ErrProfileHasDependents while
// a device is locked to it or a user is tied to it) and revokes its session tokens
// on devices outside that household at once.
func (s *Service) MoveProfile(ctx context.Context, profileID, householdID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE profiles SET household_id = ? WHERE id = ? AND (household_id = ?
		 OR (NOT EXISTS (SELECT 1 FROM devices WHERE locked_profile_id = profiles.id)
		     AND NOT EXISTS (SELECT 1 FROM users WHERE profile_id = profiles.id)))`,
		householdID, profileID, householdID)
	if err != nil {
		return fmt.Errorf("move profile: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM profiles WHERE id = ?`, profileID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUnknownProfile
		}
		if err != nil {
			return fmt.Errorf("move profile: %w", err)
		}
		return ErrProfileHasDependents
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM session_tokens WHERE profile_id = ?
		 AND device_id IN (SELECT id FROM devices WHERE household_id != ?)`, profileID, householdID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return tx.Commit()
}

// setPINColumns sets hash and salt (nil clears the PIN) and revokes all
// existing sessions of the profile.
func (s *Service) setPINColumns(ctx context.Context, profileID int64, hash, salt []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE profiles SET pin_hash = ?, pin_salt = ? WHERE id = ?`, hash, salt, profileID)
	if err != nil {
		return fmt.Errorf("store PIN: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrUnknownProfile
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM session_tokens WHERE profile_id = ?`, profileID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	for _, q := range []string{`DELETE FROM pin_failures WHERE profile_id = ?`, `DELETE FROM user_pin_failures WHERE profile_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, profileID); err != nil {
			return fmt.Errorf("reset PIN failures: %w", err)
		}
	}
	return tx.Commit()
}
