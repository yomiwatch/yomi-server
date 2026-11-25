// Package admins owns the administrator accounts (username and password),
// their persistent sign-in sessions, password changes and resets, and a
// per-username lockout against password guessing.
package admins

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"

	yomidb "github.com/yomiwatch/yomi-server/internal/db"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	ErrInvalidCredentials = errors.New("admins: invalid username or password")
	ErrAlreadySetUp       = errors.New("admins: an administrator already exists")
	ErrUsernameTaken      = errors.New("admins: username already taken")
	ErrInvalidUsername    = errors.New("admins: invalid username")
	ErrPasswordTooShort   = errors.New("admins: password too short")
	ErrPasswordTooLong    = errors.New("admins: password too long")
	ErrCannotDeleteSelf   = errors.New("admins: cannot delete yourself")
	ErrLastAdmin          = errors.New("admins: cannot delete the last administrator")
	ErrNotFound           = errors.New("admins: not found")
	ErrNoSession          = errors.New("admins: no valid session")
	ErrTooManyAttempts    = errors.New("admins: too many failed sign-in attempts")
	ErrPasswordUnchanged  = errors.New("admins: the new password is the current one")
)

// Admin is an administrator account.
type Admin struct {
	ID                 int64
	Username           string
	MustChangePassword bool
	CreatedAt          time.Time
	LastLoginAt        *time.Time
}

// Store reads and writes the admins and admin_sessions tables.
type Store struct {
	db *sql.DB
	rd *sql.DB // session lookups and listings; db unless SetReader
	// touch writes last_seen_at in the background (see db.Toucher).
	touch *yomidb.Toucher
	now   func() time.Time
	lock  lockout

	// dummyHash is checked for unknown usernames, so a sign-in for a name
	// that does not exist costs as much as one that does.
	dummyHash string
}

// New returns a Store on db; now gives the current time (nil: time.Now).
func New(db *sql.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	dummy, err := HashPassword("not-a-real-password")
	if err != nil {
		dummy = fallbackDummyHash
	}
	return &Store{db: db, rd: db, touch: yomidb.NewToucher(db, nil), now: now, dummyHash: dummy,
		lock: lockout{m: map[lockKey]*attempts{}, cap: maxLockoutKeys}}
}

// SetReader makes the store look up sessions and administrators read through r (read-only connections, see
// db.OpenReader), so its reads do not wait behind the single writer
// connection. nil keeps reading through the writer.
func (s *Store) SetReader(r *sql.DB) {
	if r != nil {
		s.rd = r
	}
}

// fallbackDummyHash is a fixed hash (600 000 iterations) of a password
// nobody uses; Authenticate checks against it for unknown usernames when
// New could not build its own dummy hash, so the cost stays the same.
const fallbackDummyHash = "pbkdf2-sha256$600000$a/bWgkv5YhrKcCUj9DK/CQ$EwY48xLGSI9LwVjX99K9xDoSo5nj9xIobdQhPGGxfho"

var usernameRE = regexp.MustCompile(`^[a-z0-9._-]{2,32}$`)

// NormalizeUsername trims and lower-cases raw and checks it against
// ^[a-z0-9._-]{2,32}$.
func NormalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernameRE.MatchString(u) {
		return "", ErrInvalidUsername
	}
	return u, nil
}

const adminColumns = `id, username, must_change_password, created_at, last_login_at`

type scanner interface{ Scan(dest ...any) error }

func scanAdmin(row scanner) (Admin, error) {
	var a Admin
	var created int64
	var last sql.NullInt64
	if err := row.Scan(&a.ID, &a.Username, &a.MustChangePassword, &created, &last); err != nil {
		return Admin{}, err
	}
	a.CreatedAt = time.Unix(created, 0)
	if last.Valid {
		t := time.Unix(last.Int64, 0)
		a.LastLoginAt = &t
	}
	return a, nil
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// Count returns the number of administrators.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admins`).Scan(&n)
	return n, err
}

// prepare normalizes the username and hashes the password.
func prepare(username, password string) (string, string, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		return "", "", err
	}
	if err := checkPasswordLen(password); err != nil {
		return "", "", err
	}
	h, err := HashPassword(password)
	if err != nil {
		return "", "", err
	}
	return u, h, nil
}

// Create adds an administrator.
func (s *Store) Create(ctx context.Context, username, password string, mustChange bool) (Admin, error) {
	u, h, err := prepare(username, password)
	if err != nil {
		return Admin{}, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO admins(username, password_hash, must_change_password, created_at) VALUES(?, ?, ?, ?)`,
		u, h, mustChange, s.now().Unix())
	if isUniqueViolation(err) {
		return Admin{}, ErrUsernameTaken
	}
	if err != nil {
		return Admin{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Admin{}, err
	}
	return s.Get(ctx, id)
}

// CreateFirst adds the first administrator; ErrAlreadySetUp when any
// administrator exists. The check and the insert are one statement, so of
// concurrent calls exactly one succeeds.
func (s *Store) CreateFirst(ctx context.Context, username, password string) (Admin, error) {
	u, h, err := prepare(username, password)
	if err != nil {
		return Admin{}, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO admins(username, password_hash, must_change_password, created_at)
		 SELECT ?, ?, 0, ? WHERE NOT EXISTS (SELECT 1 FROM admins)`,
		u, h, s.now().Unix())
	if isUniqueViolation(err) {
		// Only possible when an admin with that name exists already.
		return Admin{}, ErrAlreadySetUp
	}
	if err != nil {
		return Admin{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Admin{}, err
	} else if n != 1 {
		return Admin{}, ErrAlreadySetUp
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Admin{}, err
	}
	return s.Get(ctx, id)
}

// Get returns the administrator with id; ErrNotFound if there is none.
func (s *Store) Get(ctx context.Context, id int64) (Admin, error) {
	a, err := scanAdmin(s.rd.QueryRowContext(ctx, `SELECT `+adminColumns+` FROM admins WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Admin{}, ErrNotFound
	}
	return a, err
}

// List returns all administrators by username.
func (s *Store) List(ctx context.Context) ([]Admin, error) {
	rows, err := s.rd.QueryContext(ctx, `SELECT `+adminColumns+` FROM admins ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Admin{}
	for rows.Next() {
		a, err := scanAdmin(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// Authenticate is AuthenticateFrom without a source (one shared lockout
// per username), for callers such as the command line.
func (s *Store) Authenticate(ctx context.Context, username, password string) (Admin, error) {
	return s.AuthenticateFrom(ctx, "", username, password)
}

// AuthenticateFrom checks a username and password and records the sign-in
// time. Wrong password, unknown and invalid usernames all give
// ErrInvalidCredentials. After lockoutMax failures for one username from
// one source (the client's address) within lockoutWindow, every attempt of
// that username from that source gives ErrTooManyAttempts until the window
// has passed, also with the right password. Other sources are not locked:
// someone guessing from one device cannot lock the owner out.
func (s *Store) AuthenticateFrom(ctx context.Context, source, username, password string) (Admin, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		// No account can have this name; not counted, so arbitrary input
		// does not fill the lockout map.
		return Admin{}, ErrInvalidCredentials
	}
	now := s.now()
	// The attempt is reserved before the (slow) password check, so
	// concurrent attempts cannot all pass the lockout check.
	key := lockKey{user: u, source: source}
	r := s.lock.reserve(key, now)
	if r == reserveRefused {
		return Admin{}, ErrTooManyAttempts
	}
	outcome := attemptFailed
	defer func() { s.lock.finish(key, r, outcome) }()
	// Over-long passwords are refused before the database lookup, for
	// existing and unknown usernames alike: checking only after the
	// lookup would skip the PBKDF2 for existing users but not for unknown
	// ones (dummy hash), and the timing difference would reveal which
	// usernames exist.
	if len(password) > MaxPasswordLen {
		return Admin{}, ErrInvalidCredentials
	}
	var id int64
	var hash string
	err = s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM admins WHERE username = ?`, u).Scan(&id, &hash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		CheckPassword(s.dummyHash, password)
		return Admin{}, ErrInvalidCredentials
	case err != nil:
		outcome = attemptAborted // a database error is not a failed attempt
		return Admin{}, err
	}
	if !CheckPassword(hash, password) {
		return Admin{}, ErrInvalidCredentials
	}
	outcome = attemptSucceeded
	if _, err := s.db.ExecContext(ctx, `UPDATE admins SET last_login_at = ? WHERE id = ?`, now.Unix(), id); err != nil {
		return Admin{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes administrator id on behalf of actorID. One may not delete
// oneself or the last administrator; the count check and the delete are
// one statement, so concurrent deletes never leave zero administrators.
func (s *Store) Delete(ctx context.Context, actorID, id int64) error {
	if actorID == id {
		return ErrCannotDeleteSelf
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM admins WHERE id = ?)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM admins WHERE id = ? AND (SELECT COUNT(*) FROM admins) > 1`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrLastAdmin
	}
	return tx.Commit()
}

// ChangePassword sets a new password after checking the current one, and
// clears must_change_password. The new password must differ from the
// current one (ErrPasswordUnchanged), so a forced change cannot keep a
// temporary password.
func (s *Store) ChangePassword(ctx context.Context, id int64, current, next string) error {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM admins WHERE id = ?`, id).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if len(current) > MaxPasswordLen || !CheckPassword(hash, current) {
		return ErrInvalidCredentials
	}
	if err := checkPasswordLen(next); err != nil {
		return err
	}
	if next == current {
		return ErrPasswordUnchanged
	}
	h, err := HashPassword(next)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE admins SET password_hash = ?, must_change_password = 0 WHERE id = ?`, h, id)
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

// ResetPassword gives administrator id a new temporary password, which
// must be changed at the next sign-in, and revokes all its sessions.
func (s *Store) ResetPassword(ctx context.Context, id int64) (string, error) {
	tmp, err := TemporaryPassword()
	if err != nil {
		return "", err
	}
	h, err := HashPassword(tmp)
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var username string
	err = tx.QueryRowContext(ctx,
		`UPDATE admins SET password_hash = ?, must_change_password = 1 WHERE id = ? RETURNING username`, h, id).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions WHERE admin_id = ?`, id); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.lock.reset(username)
	return tmp, nil
}

// ResetPasswordByName is ResetPassword for a username.
func (s *Store) ResetPasswordByName(ctx context.Context, username string) (string, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		return "", ErrNotFound
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `SELECT id FROM admins WHERE username = ?`, u).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return s.ResetPassword(ctx, id)
}

const (
	lockoutMax     = 10               // failures per username and source ...
	lockoutWindow  = 15 * time.Minute // ... within this window
	maxLockoutKeys = 10000            // bound on the number of tracked keys
)

// lockKey is what the lockout counts per: a normalized username from one
// source (client address; "" for callers without one).
type lockKey struct{ user, source string }

// attempts is the lockout state of one lockKey.
type attempts struct {
	start    time.Time // start of the window (first attempt)
	failures int       // failed attempts in the window
	inflight int       // attempts reserved but not finished
}

func (a *attempts) expired(now time.Time) bool { return !now.Before(a.start.Add(lockoutWindow)) }

// evictable: not locked and no attempt in progress.
func (a *attempts) evictable(now time.Time) bool {
	return a.inflight == 0 && (a.failures < lockoutMax || a.expired(now))
}

type reservation int

const (
	reserveRefused   reservation = iota // locked: ErrTooManyAttempts
	reserveTracked                      // counted as in flight
	reserveUntracked                    // allowed, but the map is full of locked entries
)

// lockout counts failed sign-ins per lockKey, in memory. An
// attempt is reserved (in flight) before the password is checked and
// turned into a failure or a reset when it finishes, so failures plus
// attempts in flight never exceed lockoutMax.
type lockout struct {
	mu        sync.Mutex
	m         map[lockKey]*attempts
	cap       int
	lastPrune time.Time
}

func (l *lockout) reserve(u lockKey, now time.Time) reservation {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.m[u]
	if ok && a.expired(now) {
		a.start, a.failures = now, 0
	}
	if !ok {
		if !l.makeRoom(now) {
			// Every entry is locked or in use. Rather than unlock one of
			// them, this name goes untracked; the per-IP limit upstream
			// still applies.
			return reserveUntracked
		}
		a = &attempts{start: now}
		l.m[u] = a
	}
	if a.failures+a.inflight >= lockoutMax {
		return reserveRefused
	}
	a.inflight++
	return reserveTracked
}

type outcome int

const (
	attemptFailed    outcome = iota // counted as a failure
	attemptSucceeded                // resets the username's counter
	attemptAborted                  // not counted (e.g. database error)
)

// finish ends a tracked attempt.
func (l *lockout) finish(u lockKey, r reservation, o outcome) {
	if r != reserveTracked {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.m[u]
	if !ok {
		return
	}
	a.inflight--
	switch o {
	case attemptSucceeded:
		a.failures = 0
	case attemptFailed:
		a.failures++
	}
	if a.failures == 0 && a.inflight == 0 {
		delete(l.m, u)
	}
}

// makeRoom makes sure a new key fits: it prunes expired entries (at most
// once a minute unless full), then evicts the oldest evictable entry.
// False when every entry is locked or in use.
func (l *lockout) makeRoom(now time.Time) bool {
	if len(l.m) >= l.cap || now.Sub(l.lastPrune) >= time.Minute {
		for k, a := range l.m {
			if a.inflight == 0 && a.expired(now) {
				delete(l.m, k)
			}
		}
		l.lastPrune = now
	}
	if len(l.m) < l.cap {
		return true
	}
	var oldest lockKey
	var t time.Time
	found := false
	for k, a := range l.m {
		if a.evictable(now) && (!found || a.start.Before(t)) {
			oldest, t, found = k, a.start, true
		}
	}
	if !found {
		return false
	}
	delete(l.m, oldest)
	return true
}

// reset lifts the lockout of username u from every source.
func (l *lockout) reset(u string) {
	l.mu.Lock()
	for k, a := range l.m {
		if k.user != u {
			continue
		}
		if a.inflight == 0 {
			delete(l.m, k)
		} else {
			a.failures = 0
		}
	}
	l.mu.Unlock()
}

func (l *lockout) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}
