package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
)

const (
	// StaySignedInTTL is how long a "stay signed in" session lasts after
	// it was created.
	StaySignedInTTL = accounts.StaySignedInTTL
	// IdleTTL is how long any other session lasts after its last use.
	IdleTTL = accounts.IdleTTL

	// ConfirmTTL is how long a session stays confirmed after the user
	// entered their password (ConfirmPassword).
	ConfirmTTL = 10 * time.Minute
)

// Session is a browser session of a user (the token itself is only stored
// as its sha256).
type Session struct {
	ID, UserID, DeviceID int64
	CreatedAt            time.Time
	LastSeenAt           time.Time
	UserAgent            string
	StaySignedIn         bool
	// App: a session of the native app (a bearer token, not a cookie).
	App bool
	// ConfirmedUntil: until when the user's password confirmed this session
	// (zero: never).
	ConfirmedUntil time.Time
}

// Confirmed reports whether the session is confirmed at now.
func (s Session) Confirmed(now time.Time) bool {
	return now.Before(s.ConfirmedUntil)
}

func (s Session) expired(now time.Time) bool {
	return accounts.SessionExpired(s.App, s.StaySignedIn, s.CreatedAt, s.LastSeenAt, now)
}

const sessionColumns = `id, user_id, device_id, created_at, last_seen_at, user_agent, stay_signed_in, app, confirmed_until`

func scanSession(row scanner) (Session, error) {
	var se Session
	var created, seen, confirmed int64
	if err := row.Scan(&se.ID, &se.UserID, &se.DeviceID, &created, &seen, &se.UserAgent, &se.StaySignedIn, &se.App, &confirmed); err != nil {
		return Session{}, err
	}
	se.CreatedAt, se.LastSeenAt = time.Unix(created, 0), time.Unix(seen, 0)
	if confirmed != 0 {
		se.ConfirmedUntil = time.Unix(confirmed, 0)
	}
	return se, nil
}

// SessionKind says how long a session lives and where its token is kept.
type SessionKind int

const (
	// WebSession is a browser session that ends after IdleTTL unused.
	WebSession SessionKind = iota
	// WebStaySignedIn is a browser session that lasts StaySignedInTTL.
	WebStaySignedIn
	// AppSession is a native app session that ends after AppIdleTTL unused.
	AppSession
)

// NewSession starts a session of kind for userID on device deviceID (the
// session's own device of kind 'browser', for an app session too) and
// returns its token (accounts.UserTokenPrefix and 32 random bytes,
// base64url). Expired sessions of all users are deleted.
func (s *Store) NewSession(ctx context.Context, userID, deviceID int64, userAgent string, kind SessionKind) (string, error) {
	raw, err := accounts.NewToken()
	if err != nil {
		return "", err
	}
	tok := accounts.UserTokenPrefix + raw
	now := s.now().Unix()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE `+accounts.SessionExpiredSQL, now, now, now); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO user_sessions(token_hash, user_id, device_id, created_at, last_seen_at, user_agent, stay_signed_in, app)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		accounts.HashSecret(tok), userID, deviceID, now, now, userAgent, kind == WebStaySignedIn, kind == AppSession)
	if err != nil {
		return "", err
	}
	return tok, nil
}

// SessionUser returns the user and session for token; ErrNoSession for an
// unknown or expired token (an expired one is deleted). last_seen_at is
// updated at most once a minute.
func (s *Store) SessionUser(ctx context.Context, token string) (User, Session, error) {
	if token == "" {
		return User{}, Session{}, ErrNoSession
	}
	se, err := scanSession(s.rd.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM user_sessions WHERE token_hash = ?`, accounts.HashSecret(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, Session{}, ErrNoSession
	}
	if err != nil {
		return User{}, Session{}, err
	}
	now := s.now()
	if se.expired(now) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE id = ?`, se.ID); err != nil {
			return User{}, Session{}, err
		}
		return User{}, Session{}, ErrNoSession
	}
	u, err := s.Get(ctx, se.UserID)
	if errors.Is(err, ErrNotFound) {
		return User{}, Session{}, ErrNoSession
	}
	if err != nil {
		return User{}, Session{}, err
	}
	if accounts.SessionNeedsTouch(se.LastSeenAt, now) {
		// In the background, so the request does not wait for the writer.
		s.touch.Touch(fmt.Sprint("user-session:", se.ID),
			`UPDATE user_sessions SET last_seen_at = ? WHERE id = ?`, now.Unix(), se.ID)
		se.LastSeenAt = time.Unix(now.Unix(), 0)
	}
	return u, se, nil
}

// ConfirmPassword checks the password of the session's user and, when it
// is right, confirms the session for ConfirmTTL. A wrong password gives
// ErrInvalidCredentials; a session that is gone ErrNoSession. Wrong
// passwords of all the user's sessions count together in the lockout
// (sessionSource, shared with ChangePassword): after lockoutMax within
// lockoutWindow it gives ErrTooManyAttempts, also for the right password.
func (s *Store) ConfirmPassword(ctx context.Context, se Session, password string) error {
	err := s.checkSessionPassword(ctx, se.UserID, password)
	if errors.Is(err, ErrNotFound) {
		return ErrNoSession
	}
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE user_sessions SET confirmed_until = ? WHERE id = ? AND user_id = ?`,
		s.now().Add(ConfirmTTL).Unix(), se.ID, se.UserID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrNoSession
	}
	return nil
}

// WaitTouches waits until the background last_seen_at updates are done.
func (s *Store) WaitTouches() { s.touch.Wait() }

// RevokeToken ends the session of token (sign out); an unknown token is
// not an error.
func (s *Store) RevokeToken(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE token_hash = ?`, accounts.HashSecret(token))
	return err
}

// RevokeOthers ends all sessions of userID except the one of keepToken and
// deletes the user's other browser devices (the caller stops their plays).
func (s *Store) RevokeOthers(ctx context.Context, userID int64, keepToken string) error {
	keepHash := accounts.HashSecret(keepToken)
	var keepDevice int64 // 0: no such session, so no device is kept
	err := s.db.QueryRowContext(ctx, `SELECT device_id FROM user_sessions WHERE user_id = ? AND token_hash = ?`,
		userID, keepHash).Scan(&keepDevice)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE user_id = ? AND token_hash != ?`, userID, keepHash); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM devices WHERE user_id = ? AND kind = 'browser' AND id != ?`, userID, keepDevice)
	return err
}

// RevokeAll ends all sessions of userID and deletes its browser devices
// (TV devices are never tied to a user).
func (s *Store) RevokeAll(ctx context.Context, userID int64) error {
	return revokeAll(ctx, s.db, userID)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func revokeAll(ctx context.Context, x execer, userID int64) error {
	if _, err := x.ExecContext(ctx, `DELETE FROM user_sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, `DELETE FROM devices WHERE user_id = ? AND kind = 'browser'`, userID)
	return err
}
