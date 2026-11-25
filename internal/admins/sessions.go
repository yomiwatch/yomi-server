package admins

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
	StaySignedInTTL = 30 * 24 * time.Hour
	// IdleTTL is how long any other session lasts after its last use.
	IdleTTL = 12 * time.Hour
	// touchInterval: last_seen_at is written at most this often.
	touchInterval = time.Minute
)

// Session is a sign-in session of an administrator (the token itself is
// only stored as its sha256).
type Session struct {
	ID           int64
	AdminID      int64
	CreatedAt    time.Time
	LastSeenAt   time.Time
	UserAgent    string
	StaySignedIn bool
}

// expiredSQL matches expired sessions (the same rule as Session.expired);
// both parameters are now.Unix().
var expiredSQL = fmt.Sprintf(`((stay_signed_in = 1 AND created_at <= ? - %d) OR (stay_signed_in = 0 AND last_seen_at <= ? - %d))`,
	int64(StaySignedInTTL/time.Second), int64(IdleTTL/time.Second))

func (s Session) expired(now time.Time) bool {
	if s.StaySignedIn {
		return !now.Before(s.CreatedAt.Add(StaySignedInTTL))
	}
	return !now.Before(s.LastSeenAt.Add(IdleTTL))
}

const sessionColumns = `id, admin_id, created_at, last_seen_at, user_agent, stay_signed_in`

func scanSession(row scanner) (Session, error) {
	var se Session
	var created, seen int64
	if err := row.Scan(&se.ID, &se.AdminID, &created, &seen, &se.UserAgent, &se.StaySignedIn); err != nil {
		return Session{}, err
	}
	se.CreatedAt, se.LastSeenAt = time.Unix(created, 0), time.Unix(seen, 0)
	return se, nil
}

// NewSession starts a session for adminID and returns its token (32 random
// bytes, base64url). Expired sessions of all administrators are deleted.
func (s *Store) NewSession(ctx context.Context, adminID int64, userAgent string, stay bool) (string, error) {
	tok, err := accounts.NewToken()
	if err != nil {
		return "", err
	}
	now := s.now().Unix()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE `+expiredSQL, now, now); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO admin_sessions(token_hash, admin_id, created_at, last_seen_at, user_agent, stay_signed_in)
		 VALUES(?, ?, ?, ?, ?, ?)`,
		accounts.HashSecret(tok), adminID, now, now, userAgent, stay)
	if err != nil {
		return "", err
	}
	return tok, nil
}

// SessionAdmin returns the administrator and session for token;
// ErrNoSession for an unknown or expired token (an expired one is
// deleted). last_seen_at is updated at most once a minute.
func (s *Store) SessionAdmin(ctx context.Context, token string) (Admin, Session, error) {
	if token == "" {
		return Admin{}, Session{}, ErrNoSession
	}
	se, err := scanSession(s.rd.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM admin_sessions WHERE token_hash = ?`, accounts.HashSecret(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Admin{}, Session{}, ErrNoSession
	}
	if err != nil {
		return Admin{}, Session{}, err
	}
	now := s.now()
	if se.expired(now) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE id = ?`, se.ID); err != nil {
			return Admin{}, Session{}, err
		}
		return Admin{}, Session{}, ErrNoSession
	}
	a, err := s.Get(ctx, se.AdminID)
	if errors.Is(err, ErrNotFound) {
		return Admin{}, Session{}, ErrNoSession
	}
	if err != nil {
		return Admin{}, Session{}, err
	}
	if now.Sub(se.LastSeenAt) >= touchInterval {
		// In the background, so the request does not wait for the writer.
		s.touch.Touch(fmt.Sprint("admin-session:", se.ID),
			`UPDATE admin_sessions SET last_seen_at = ? WHERE id = ?`, now.Unix(), se.ID)
		se.LastSeenAt = time.Unix(now.Unix(), 0)
	}
	return a, se, nil
}

// WaitTouches waits until the background last_seen_at updates are done.
func (s *Store) WaitTouches() { s.touch.Wait() }

// Sessions returns the unexpired sessions of adminID, most recently used
// first.
func (s *Store) Sessions(ctx context.Context, adminID int64) ([]Session, error) {
	now := s.now().Unix()
	rows, err := s.rd.QueryContext(ctx,
		`SELECT `+sessionColumns+` FROM admin_sessions WHERE admin_id = ? AND NOT `+expiredSQL+`
		 ORDER BY last_seen_at DESC, id DESC`, adminID, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Session{}
	for rows.Next() {
		se, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, se)
	}
	return list, rows.Err()
}

// RevokeSession ends session sessionID of adminID; ErrNotFound if adminID
// has no such session.
func (s *Store) RevokeSession(ctx context.Context, adminID, sessionID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE id = ? AND admin_id = ?`, sessionID, adminID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrNotFound
	}
	return nil
}

// RevokeToken ends the session of token (sign out); an unknown token is
// not an error.
func (s *Store) RevokeToken(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, accounts.HashSecret(token))
	return err
}

// RevokeOthers ends all sessions of adminID except the one of keepToken.
func (s *Store) RevokeOthers(ctx context.Context, adminID int64, keepToken string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE admin_id = ? AND token_hash != ?`,
		adminID, accounts.HashSecret(keepToken))
	return err
}
