// Package users owns the watcher accounts: users with a username and
// password who belong to one household, their browser sessions, the
// invitations that create them and the links that reset their password.
// Administrators live in package admins; the two have separate username
// namespaces.
package users

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"modernc.org/sqlite"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	yomidb "github.com/yomiwatch/yomi-server/internal/db"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// MinPasswordLen is the minimum length of a user's password.
	MinPasswordLen = 10
	// InviteTTL is how long an invitation can be accepted.
	InviteTTL = 7 * 24 * time.Hour
	// PasswordLinkTTL is how long a password link can be used.
	PasswordLinkTTL = 7 * 24 * time.Hour

	lockoutMax     = 10               // failures per username and source ...
	lockoutWindow  = 15 * time.Minute // ... within this window
	maxLockoutKeys = 10000            // bound on the number of tracked keys

	// lockAllMax failures per username from all sources together within
	// lockAllWindow lock its sign-ins from everywhere (s.lockAll), so many
	// addresses cannot each make lockoutMax guesses. A stranger can then
	// block a user's sign-in for a while; signed-in sessions keep working.
	lockAllMax, lockAllWindow = 50, 15 * time.Minute
	lockAllSource             = "*" // the one source in s.lockAll

	// sessionSource is the source under which wrong passwords of a
	// signed-in user (ConfirmPassword, ChangePassword) count in s.lock:
	// all sessions of a user share it.
	sessionSource = "session"
)

var (
	ErrNotFound            = errors.New("users: not found")
	ErrUsernameTaken       = errors.New("users: username already taken")
	ErrInvalidCredentials  = errors.New("users: invalid username or password")
	ErrTooManyAttempts     = errors.New("users: too many failed sign-in attempts")
	ErrInvalidBinding      = errors.New("users: invalid household, profile or manage setting")
	ErrInvitationInvalid   = errors.New("users: invitation is invalid, used, revoked or expired")
	ErrPasswordLinkInvalid = errors.New("users: password link is invalid, used or expired")
	ErrNoSession           = errors.New("users: no valid session")
)

// User is a watcher account.
type User struct {
	ID          int64
	Username    string
	HouseholdID int64
	ProfileID   int64 // 0 = the whole household
	CanManage   bool
	CreatedAt   time.Time
	LastLoginAt *time.Time
}

// Binding says which household a user belongs to and what they may do in
// it: ProfileID 0 is the whole household; CanManage requires ProfileID 0.
type Binding struct {
	HouseholdID, ProfileID int64
	CanManage              bool
}

// Store reads and writes the users, user_sessions, invitations and
// password_links tables.
type Store struct {
	db    *sql.DB
	rd    *sql.DB // lookups; db unless SetReader
	touch *yomidb.Toucher
	now   func() time.Time
	// lock counts failed password checks per username and source (client
	// address, or sessionSource); lockAll per username from all sources.
	lock    *accounts.Lockout
	lockAll *accounts.Lockout

	// dummyHash is checked for unknown usernames, so a sign-in for a name
	// that does not exist costs as much as one that does.
	dummyHash string
}

// New returns a Store on db; now gives the current time (nil: time.Now).
func New(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, rd: db, touch: yomidb.NewToucher(db, nil), now: now,
		dummyHash: accounts.DummyHash(),
		lock:      accounts.NewLockout(lockoutMax, lockoutWindow, maxLockoutKeys),
		lockAll:   accounts.NewLockout(lockAllMax, lockAllWindow, maxLockoutKeys)}
}

// SetReader makes the store read through r (read-only connections, see
// db.OpenReader). nil keeps reading through the writer.
func (s *Store) SetReader(r *sql.DB) {
	if r != nil {
		s.rd = r
	}
}

// Locked reports whether sign-ins for username are currently locked: from
// some source (also sessionSource), or from all (s.lockAll).
func (s *Store) Locked(username string) bool {
	u, err := accounts.NormalizeUsername(username)
	if err != nil {
		return false
	}
	now := s.now()
	return s.lock.Locked(u, now) || s.lockAll.Locked(u, now)
}

// resetLocks lifts every lockout of username.
func (s *Store) resetLocks(username string) {
	s.lock.Reset(username)
	s.lockAll.Reset(username)
}

// checkSessionPassword checks the password of user id for a signed-in
// session, counted in s.lock under (username, sessionSource) like a
// sign-in: ErrTooManyAttempts when refused (also with the right password),
// ErrInvalidCredentials when wrong, ErrNotFound without the user.
func (s *Store) checkSessionPassword(ctx context.Context, id int64, password string) error {
	var username, hash string
	err := s.db.QueryRowContext(ctx, `SELECT username, password_hash FROM users WHERE id = ?`, id).Scan(&username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// Reserved before the (slow) check, so concurrent attempts cannot all
	// pass the lockout.
	r := s.lock.Reserve(username, sessionSource, s.now())
	if r.Refused() {
		return ErrTooManyAttempts
	}
	if len(password) > accounts.MaxPasswordLen || !accounts.CheckPassword(hash, password) {
		s.lock.Finish(r, accounts.Failed, s.now())
		return ErrInvalidCredentials
	}
	s.lock.Finish(r, accounts.Succeeded, s.now())
	return nil
}

type scanner interface{ Scan(dest ...any) error }

const userColumns = `id, username, household_id, profile_id, can_manage, created_at, last_login_at`

func scanUser(row scanner) (User, error) {
	var u User
	var profile, last sql.NullInt64
	var created int64
	if err := row.Scan(&u.ID, &u.Username, &u.HouseholdID, &profile, &u.CanManage, &created, &last); err != nil {
		return User{}, err
	}
	u.ProfileID = profile.Int64
	u.CreatedAt = time.Unix(created, 0)
	if last.Valid {
		t := time.Unix(last.Int64, 0)
		u.LastLoginAt = &t
	}
	return u, nil
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// nullID maps 0 to NULL.
func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// checkBinding validates a household/profile/manage combination.
func checkBinding(ctx context.Context, q queryer, b Binding) error {
	if b.ProfileID != 0 && b.CanManage {
		return ErrInvalidBinding
	}
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM households WHERE id = ?)`, b.HouseholdID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrInvalidBinding
	}
	if b.ProfileID != 0 {
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ? AND household_id = ?)`,
			b.ProfileID, b.HouseholdID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrInvalidBinding
		}
	}
	return nil
}

// Get returns the user with id; ErrNotFound if there is none.
func (s *Store) Get(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.rd.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// List returns the users of householdID (0: all households), ordered by
// household and username.
func (s *Store) List(ctx context.Context, householdID int64) ([]User, error) {
	rows, err := s.rd.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE (? = 0 OR household_id = ?) ORDER BY household_id, username`,
		householdID, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// SetBinding changes the household, profile and manage flag of user id.
// When any of them changes the user's sessions and browser devices are
// deleted (RevokeAll), so no session keeps the old access. When the
// household or profile changes, the user's unused claimed pairing codes go
// too, so a pending claim cannot land a TV in the household they left.
func (s *Store) SetBinding(ctx context.Context, id int64, b Binding) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cur Binding
	var profile sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT household_id, profile_id, can_manage FROM users WHERE id = ?`, id).
		Scan(&cur.HouseholdID, &profile, &cur.CanManage)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	cur.ProfileID = profile.Int64
	if err := checkBinding(ctx, tx, b); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET household_id = ?, profile_id = ?, can_manage = ? WHERE id = ?`,
		b.HouseholdID, nullID(b.ProfileID), b.CanManage, id); err != nil {
		return err
	}
	if cur != b {
		if err := revokeAll(ctx, tx, id); err != nil {
			return err
		}
	}
	if cur.HouseholdID != b.HouseholdID || cur.ProfileID != b.ProfileID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM pairing_codes WHERE claimed_by_user_id = ? AND used = 0`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Delete removes user id; its sessions and browser devices go with it
// (foreign key cascade).
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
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

// AuthenticateFrom checks a username and password and records the sign-in
// time. Wrong password, unknown and invalid usernames all give
// ErrInvalidCredentials, and unknown names lock like known ones. After
// lockoutMax failures for one username from one source within
// lockoutWindow, every attempt of that username from that source gives
// ErrTooManyAttempts until the window has passed, also with the right
// password; after lockAllMax failures from all sources together within
// lockAllWindow, every attempt from anywhere does.
func (s *Store) AuthenticateFrom(ctx context.Context, source, username, password string) (User, error) {
	locks := []accounts.LockRef{{Lock: s.lock, Source: source}, {Lock: s.lockAll, Source: lockAllSource}}
	id, err := accounts.Authenticate(ctx, locks, s.dummyHash, s.now, username, password,
		func(ctx context.Context, name string) (id int64, hash string, err error) {
			err = s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, name).Scan(&id, &hash)
			return
		})
	switch {
	case errors.Is(err, accounts.ErrInvalidCredentials):
		return User{}, ErrInvalidCredentials
	case errors.Is(err, accounts.ErrTooManyAttempts):
		return User{}, ErrTooManyAttempts
	case err != nil:
		return User{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, s.now().Unix(), id); err != nil {
		return User{}, err
	}
	return s.Get(ctx, id)
}

// ChangePassword sets a new password after checking the current one. A
// wrong current password counts in the same lockout as ConfirmPassword
// (ErrTooManyAttempts when refused). Ending the user's other sessions is up
// to the caller (RevokeOthers).
func (s *Store) ChangePassword(ctx context.Context, id int64, current, next string) error {
	if err := s.checkSessionPassword(ctx, id, current); err != nil {
		return err
	}
	if err := accounts.CheckLen(next, MinPasswordLen); err != nil {
		return err
	}
	h, err := accounts.HashPassword(next)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, h, id)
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
