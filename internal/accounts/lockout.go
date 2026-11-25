package accounts

import (
	"sync"
	"time"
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

// Outcome is how an attempt ended.
type Outcome int

const (
	Failed    Outcome = iota // counted as a failure
	Succeeded                // resets the username's counter
	Aborted                  // not counted (e.g. database error)
)

type reserveState int

const (
	reserveRefused   reserveState = iota // locked
	reserveTracked                       // counted as in flight
	reserveUntracked                     // allowed, but the map is full of locked entries
)

// Reservation is the result of Lockout.Reserve; pass it to Finish.
type Reservation struct {
	key   lockKey
	state reserveState
}

// Refused reports whether the user is locked and the attempt must not be
// made.
func (r Reservation) Refused() bool { return r.state == reserveRefused }

// Lockout counts failed sign-ins per username and source, in memory. An
// attempt is reserved (in flight) before the password is checked and
// turned into a failure or a reset when it finishes, so failures plus
// attempts in flight never exceed the maximum.
type Lockout struct {
	mu        sync.Mutex
	m         map[lockKey]*attempts
	max       int
	window    time.Duration
	cap       int
	lastPrune time.Time
}

// NewLockout returns a Lockout that refuses a username from one source
// after max failures within window, and tracks at most capKeys keys.
func NewLockout(max int, window time.Duration, capKeys int) *Lockout {
	return &Lockout{m: map[lockKey]*attempts{}, max: max, window: window, cap: capKeys}
}

func (l *Lockout) expired(a *attempts, now time.Time) bool {
	return !now.Before(a.start.Add(l.window))
}

// evictable: not locked and no attempt in progress.
func (l *Lockout) evictable(a *attempts, now time.Time) bool {
	return a.inflight == 0 && (a.failures < l.max || l.expired(a, now))
}

// Reserve starts an attempt of user from source. If the result is
// Refused, the user is locked; otherwise call Finish when done.
func (l *Lockout) Reserve(user, source string, now time.Time) Reservation {
	key := lockKey{user, source}
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.m[key]
	if ok && l.expired(a, now) {
		a.start, a.failures = now, 0
	}
	if !ok {
		if !l.makeRoom(now) {
			// Every entry is locked or in use. Rather than unlock one of
			// them, this name goes untracked; the per-IP limit upstream
			// still applies.
			return Reservation{key, reserveUntracked}
		}
		a = &attempts{start: now}
		l.m[key] = a
	}
	if a.failures+a.inflight >= l.max {
		return Reservation{key, reserveRefused}
	}
	a.inflight++
	return Reservation{key, reserveTracked}
}

// Finish ends an attempt reserved with Reserve.
func (l *Lockout) Finish(res Reservation, o Outcome, now time.Time) {
	if res.state != reserveTracked {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.m[res.key]
	if !ok {
		return
	}
	a.inflight--
	switch o {
	case Succeeded:
		a.failures = 0
	case Failed:
		a.failures++
	}
	if a.failures == 0 && a.inflight == 0 {
		delete(l.m, res.key)
	}
}

// makeRoom makes sure a new key fits: it prunes expired entries (at most
// once a minute unless full), then evicts the oldest evictable entry.
// False when every entry is locked or in use.
func (l *Lockout) makeRoom(now time.Time) bool {
	if len(l.m) >= l.cap || now.Sub(l.lastPrune) >= time.Minute {
		for k, a := range l.m {
			if a.inflight == 0 && l.expired(a, now) {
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
		if l.evictable(a, now) && (!found || a.start.Before(t)) {
			oldest, t, found = k, a.start, true
		}
	}
	if !found {
		return false
	}
	delete(l.m, oldest)
	return true
}

// Reset lifts the lockout of user from every source.
func (l *Lockout) Reset(user string) {
	l.mu.Lock()
	for k, a := range l.m {
		if k.user != user {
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

// Locked reports whether user has max failures within the window from any
// source.
func (l *Lockout) Locked(user string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, a := range l.m {
		if k.user == user && a.failures >= l.max && !l.expired(a, now) {
			return true
		}
	}
	return false
}

// Len returns the number of tracked keys.
func (l *Lockout) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}
