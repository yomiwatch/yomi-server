package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	// StaySignedInTTL is how long a "stay signed in" session lasts after
	// it was created.
	StaySignedInTTL = 30 * 24 * time.Hour
	// IdleTTL is how long any other session lasts after its last use.
	IdleTTL = 12 * time.Hour
	// TouchInterval: last_seen_at is written at most this often.
	TouchInterval = time.Minute
)

// ErrInvalidCredentials is returned by Authenticate for an unknown or
// invalid username or a wrong password; ErrTooManyAttempts when the
// lockout refuses the attempt.
var (
	ErrInvalidCredentials = errors.New("accounts: invalid username or password")
	ErrTooManyAttempts    = errors.New("accounts: too many failed sign-in attempts")
)

// Authenticate is the sign-in flow shared by administrators and users.
// lookup returns the id and password hash of the account called name
// (already normalized), or sql.ErrNoRows. Wrong password, unknown and
// invalid usernames all give ErrInvalidCredentials; a refused attempt
// gives ErrTooManyAttempts. The attempt is reserved with lock before the
// (slow) password check, so concurrent attempts cannot all pass it.
// Unknown names are checked against dummyHash, and over-long passwords
// are refused before the lookup for all names alike, so timing does not
// reveal which usernames exist. On success the caller records the
// sign-in itself.
func Authenticate(ctx context.Context, lock *Lockout, dummyHash string, now func() time.Time,
	source, username, password string,
	lookup func(ctx context.Context, name string) (id int64, hash string, err error)) (int64, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		// No account can have this name; not counted, so arbitrary input
		// does not fill the lockout map.
		return 0, ErrInvalidCredentials
	}
	r := lock.Reserve(u, source, now())
	if r.Refused() {
		return 0, ErrTooManyAttempts
	}
	outcome := Failed
	defer func() { lock.Finish(r, outcome, now()) }()
	if len(password) > MaxPasswordLen {
		return 0, ErrInvalidCredentials
	}
	id, hash, err := lookup(ctx, u)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		CheckPassword(dummyHash, password)
		return 0, ErrInvalidCredentials
	case err != nil:
		outcome = Aborted // a database error is not a failed attempt
		return 0, err
	}
	if !CheckPassword(hash, password) {
		return 0, ErrInvalidCredentials
	}
	outcome = Succeeded
	return id, nil
}

// SessionExpiredSQL matches expired rows of a session table (columns
// stay_signed_in, created_at, last_seen_at); both parameters are
// now.Unix().
var SessionExpiredSQL = fmt.Sprintf(`((stay_signed_in = 1 AND created_at <= ? - %d) OR (stay_signed_in = 0 AND last_seen_at <= ? - %d))`,
	int64(StaySignedInTTL/time.Second), int64(IdleTTL/time.Second))

// SessionExpired is the Go form of SessionExpiredSQL.
func SessionExpired(stay bool, created, lastSeen, now time.Time) bool {
	if stay {
		return !now.Before(created.Add(StaySignedInTTL))
	}
	return !now.Before(lastSeen.Add(IdleTTL))
}

// SessionNeedsTouch reports whether last_seen_at is old enough to be
// written again.
func SessionNeedsTouch(lastSeen, now time.Time) bool { return now.Sub(lastSeen) >= TouchInterval }
