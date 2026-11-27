package users

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
)

// CreatePasswordLink makes a single-use link token for userID to set a new
// password, replacing the user's earlier unused links.
func (s *Store) CreatePasswordLink(ctx context.Context, userID int64) (string, time.Time, error) {
	tok, err := accounts.NewToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires := now.Add(PasswordLinkTTL)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)`, userID).Scan(&ok); err != nil {
		return "", time.Time{}, err
	}
	if !ok {
		return "", time.Time{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM password_links WHERE user_id = ? AND used_at IS NULL`, userID); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO password_links(token_hash, user_id, created_at, expires_at) VALUES(?, ?, ?, ?)`,
		accounts.HashSecret(tok), userID, now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, err
	}
	return tok, time.Unix(expires.Unix(), 0), nil
}

// PasswordLinkUser returns the user a valid (unused, unexpired) link
// belongs to; ErrPasswordLinkInvalid otherwise.
func (s *Store) PasswordLinkUser(ctx context.Context, token string) (User, error) {
	u, err := scanUser(s.rd.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.household_id, u.profile_id, u.can_manage, u.created_at, u.last_login_at, u.is_admin, u.must_change_password
		 FROM password_links l JOIN users u ON u.id = l.user_id
		 WHERE l.token_hash = ? AND l.used_at IS NULL AND l.expires_at > ?`,
		accounts.HashSecret(token), s.now().Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrPasswordLinkInvalid
	}
	return u, err
}

// UsePasswordLink sets the user's password through a link, marks the link
// used, ends all the user's sessions and clears their sign-in lockout. A
// password that is too short or long does not use up the link.
func (s *Store) UsePasswordLink(ctx context.Context, token, password string) (User, error) {
	if err := accounts.CheckLen(password, MinPasswordLen); err != nil {
		return User{}, err
	}
	h, err := accounts.HashPassword(password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var id int64
	err = tx.QueryRowContext(ctx,
		`UPDATE password_links SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ? RETURNING user_id`,
		now, accounts.HashSecret(token), now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrPasswordLinkInvalid
	}
	if err != nil {
		return User{}, err
	}
	var username string
	if err := tx.QueryRowContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = 0 WHERE id = ? RETURNING username`, h, id).Scan(&username); err != nil {
		return User{}, err
	}
	if err := revokeAll(ctx, tx, id); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	s.resetLocks(username)
	return s.Get(ctx, id)
}
