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
	// AppIdleTTL is how long an app session lasts after its last use.
	AppIdleTTL = 90 * 24 * time.Hour
	// TouchInterval: last_seen_at is written at most this often.
	TouchInterval = time.Minute
	// UserTokenPrefix starts every user session token: in the user cookie
	// of a browser, and as the bearer token of the app.
	UserTokenPrefix = "yu_"
)

// ErrInvalidCredentials is returned by Authenticate for an unknown or
// invalid username or a wrong password; ErrTooManyAttempts when the
// lockout refuses the attempt.
var (
	ErrInvalidCredentials = errors.New("accounts: invalid username or password")
	ErrTooManyAttempts    = errors.New("accounts: too many failed sign-in attempts")
)

// LockRef is one lockout an attempt counts in, under Source.
type LockRef struct {
	Lock   *Lockout
	Source string
}

// Authenticate is the sign-in flow shared by administrators and users.
// lookup returns the id and password hash of the account called name
// (already normalized), or sql.ErrNoRows. Wrong password, unknown and
// invalid usernames all give ErrInvalidCredentials; a refused attempt
// gives ErrTooManyAttempts. The attempt is reserved in every lock (each
// under its own source) before the (slow) password check, so concurrent
// attempts cannot all pass it; it is refused when any lock refuses, and
// finishes in all of them with the same outcome. Unknown names are
// checked against dummyHash and counted like known ones, and over-long
// passwords are refused before the lookup for all names alike, so neither
// answers nor timing reveal which usernames exist. On success the caller
// records the sign-in itself.
func Authenticate(ctx context.Context, locks []LockRef, dummyHash string, now func() time.Time,
	username, password string,
	lookup func(ctx context.Context, name string) (id int64, hash string, err error)) (int64, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		// No account can have this name; not counted, so arbitrary input
		// does not fill the lockout map.
		return 0, ErrInvalidCredentials
	}
	finish, ok := reserveAll(locks, u, now)
	if !ok {
		return 0, ErrTooManyAttempts
	}
	outcome := Failed
	defer func() { finish(outcome) }()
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

// reserveAll reserves an attempt of user in every lock. False when one
// refuses (the others are then given back); otherwise finish ends the
// attempt in all of them with one outcome.
func reserveAll(locks []LockRef, user string, now func() time.Time) (finish func(Outcome), ok bool) {
	res := make([]Reservation, 0, len(locks))
	end := func(o Outcome) {
		t := now()
		for i, r := range res {
			locks[i].Lock.Finish(r, o, t)
		}
	}
	t := now()
	for _, l := range locks {
		r := l.Lock.Reserve(user, l.Source, t)
		if r.Refused() {
			end(Aborted)
			return nil, false
		}
		res = append(res, r)
	}
	return end, true
}

// SessionExpiredSQL matches expired rows of a session table (columns
// app, stay_signed_in, created_at, last_seen_at); all three parameters
// are now.Unix().
var SessionExpiredSQL = fmt.Sprintf(`((app = 1 AND last_seen_at <= ? - %d) OR (app = 0 AND stay_signed_in = 1 AND created_at <= ? - %d) OR (app = 0 AND stay_signed_in = 0 AND last_seen_at <= ? - %d))`,
	int64(AppIdleTTL/time.Second), int64(StaySignedInTTL/time.Second), int64(IdleTTL/time.Second))

// SessionExpired is the Go form of SessionExpiredSQL.
func SessionExpired(app, stay bool, created, lastSeen, now time.Time) bool {
	if app {
		return !now.Before(lastSeen.Add(AppIdleTTL))
	}
	if stay {
		return !now.Before(created.Add(StaySignedInTTL))
	}
	return !now.Before(lastSeen.Add(IdleTTL))
}

// SessionNeedsTouch reports whether last_seen_at is old enough to be
// written again.
func SessionNeedsTouch(lastSeen, now time.Time) bool { return now.Sub(lastSeen) >= TouchInterval }
