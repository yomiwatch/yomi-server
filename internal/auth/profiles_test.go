package auth

import (
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestProfileWithoutPIN(t *testing.T) {
	s, d, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	tok, err := s.SelectProfile(t.Context(), dev, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 3+43 || tok[:3] != "ys_" {
		t.Fatalf("session token %q", tok)
	}
	id, err := s.AuthenticateToken(t.Context(), tok)
	if err != nil || id.DeviceID != dev || id.ProfileID != p {
		t.Fatalf("identity %+v %v", id, err)
	}
}

func TestPINRequiredAndChecked(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	for _, bad := range []string{"123", "12345", "abcd", "12a4", "١٢٣٤"} {
		if err := s.SetPIN(ctx, p, bad); err == nil {
			t.Errorf("PIN %q accepted", bad)
		}
	}
	if err := s.SetPIN(ctx, p, "0420"); err != nil {
		t.Fatal(err)
	}
	var hash, salt []byte
	d.QueryRow(`SELECT pin_hash, pin_salt FROM profiles WHERE id=?`, p).Scan(&hash, &salt)
	if len(hash) != 32 || len(salt) != 16 || string(hash) == "0420" {
		t.Fatalf("hash %d bytes, salt %d bytes", len(hash), len(salt))
	}
	if _, err := s.SelectProfile(ctx, dev, p, ""); !errors.Is(err, ErrWrongPIN) {
		t.Fatalf("without PIN: %v", err)
	}
	if _, err := s.SelectProfile(ctx, dev, p, "0420"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPIN(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectProfile(ctx, dev, p, ""); err != nil {
		t.Fatalf("after clearing the PIN: %v", err)
	}
}

func TestWrongPIN6TimesBlocked(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	_, dev2 := pairDevice(t, s, "tv2")
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("6th wrong attempt: %v", err)
	}
	// The correct PIN is refused too while the window lasts.
	if _, err := s.SelectProfile(ctx, dev, p, "1234"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("correct PIN during block: %v", err)
	}
	// Another device has its own counter.
	if _, err := s.SelectProfile(ctx, dev2, p, "1234"); err != nil {
		t.Fatalf("other device: %v", err)
	}
	c.add(time.Minute)
	if _, err := s.SelectProfile(ctx, dev, p, "1234"); err != nil {
		t.Fatalf("after a minute: %v", err)
	}
}

func TestPINUsesConstantTimeCompare(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	s.SetPIN(ctx, p, "1234")
	orig := constantTimeEqual
	calls := 0
	constantTimeEqual = func(a, b []byte) int { calls++; return orig(a, b) }
	t.Cleanup(func() { constantTimeEqual = orig })
	s.SelectProfile(ctx, dev, p, "0000")
	s.SelectProfile(ctx, dev, p, "1234")
	if calls != 2 {
		t.Fatalf("constant-time compare used %d times, want 2", calls)
	}
}

func TestSelectUnknownProfile(t *testing.T) {
	s, _, _ := newTest(t)
	_, dev := pairDevice(t, s, "tv")
	if _, err := s.SelectProfile(t.Context(), dev, 999, ""); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("unknown profile: %v", err)
	}
}

func TestPINIterationsDefault(t *testing.T) {
	if defaultPINIterations != 600000 {
		t.Fatalf("default iterations %d, want 600000", defaultPINIterations)
	}
}

func TestConcurrentWrongPINsLimited(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	// Each derivation takes a while, so the attempts really overlap.
	orig := pinIterations
	pinIterations = 200000
	t.Cleanup(func() { pinIterations = orig })
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	const n = 40
	errs := make(chan error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.SelectProfile(ctx, dev, p, "0000")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	wrong, many := 0, 0
	for err := range errs {
		switch {
		case errors.Is(err, ErrWrongPIN):
			wrong++
		case errors.Is(err, ErrTooManyAttempts):
			many++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wrong > 5 || wrong+many != n {
		t.Fatalf("%d times ErrWrongPIN, %d times ErrTooManyAttempts; want at most 5 checked", wrong, many)
	}
}

func TestSetAndClearPINRevokeSessions(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	other := addProfile(t, d, "B")
	sess, _ := s.SelectProfile(ctx, dev, p, "")
	otherSess, _ := s.SelectProfile(ctx, dev, other, "")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session after SetPIN: %v", err)
	}
	if _, err := s.AuthenticateToken(ctx, otherSess); err != nil {
		t.Fatalf("session of another profile revoked: %v", err)
	}
	sess, err := s.SelectProfile(ctx, dev, p, "1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPIN(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session after ClearPIN: %v", err)
	}
}

func TestPINLockEscalates(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	// wrong5 enters 5 wrong PINs; the 5th sets a lock.
	wrong5 := func(round int) {
		t.Helper()
		for i := range 5 {
			_, err := s.SelectProfile(ctx, dev, p, "0000")
			if !errors.Is(err, ErrWrongPIN) {
				t.Fatalf("round %d attempt %d: %v", round, i+1, err)
			}
			if locked := errors.Is(err, ErrPINLocked); locked != (i == 4) {
				t.Fatalf("round %d attempt %d: locked = %v", round, i+1, locked)
			}
		}
	}
	// Each round of 5 wrong PINs doubles the lock: 1, 2, 4 minutes.
	for round, lock := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		wrong5(round + 1)
		c.add(lock - time.Second)
		if _, err := s.SelectProfile(ctx, dev, p, "1234"); !errors.Is(err, ErrTooManyAttempts) {
			t.Fatalf("round %d: right PIN just before the lock ends: %v", round+1, err)
		}
		c.add(time.Second)
	}
	// The lock survives a restart (it is in the database).
	wrong5(4)
	s2 := New(d, c.now)
	if _, err := s2.SelectProfile(ctx, dev, p, "1234"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after a restart: %v", err)
	}
	c.add(8 * time.Minute)
	// The right PIN resets the count: the next lock is 1 minute again.
	if _, err := s2.SelectProfile(ctx, dev, p, "1234"); err != nil {
		t.Fatal(err)
	}
	s = s2
	wrong5(5)
	c.add(time.Minute)
	if _, err := s.SelectProfile(ctx, dev, p, "1234"); err != nil {
		t.Fatalf("after a reset the lock should be 1 minute: %v", err)
	}
	// A new PIN clears the count.
	wrong5(6)
	if err := s.SetPIN(ctx, p, "5678"); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM pin_failures`).Scan(&n)
	if n != 0 {
		t.Fatalf("pin_failures rows after a new PIN: %d", n)
	}
}

func TestPINLockIsCapped(t *testing.T) {
	if got := pinLockFor(5 * 40); got != maxPINLock {
		t.Fatalf("lock after 200 failures = %v, want %v", got, maxPINLock)
	}
	if got := pinLockFor(5); got != time.Minute {
		t.Fatalf("first lock = %v", got)
	}
}

// addBrowser adds a browser device of a (new) user of household 1 and
// returns the user and device ids.
func addBrowser(t *testing.T, d *sql.DB, user int64) int64 {
	t.Helper()
	if user == 0 {
		r, err := d.Exec(`INSERT INTO users(username, password_hash, household_id, created_at) VALUES('u'||abs(random()), 'x', 1, 0)`)
		if err != nil {
			t.Fatal(err)
		}
		user, _ = r.LastInsertId()
	}
	r, err := d.Exec(`INSERT INTO devices(name, token_hash, household_id, kind, user_id, created_at, last_seen)
		VALUES('b', 'browser:'||abs(random()), 1, 'browser', ?, 0, 0)`, user)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

// The wrong PINs of a browser count for its user: a new browser device
// (signing in again) and a restart do not reset them.
func TestBrowserPINFailuresCountPerUser(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	p := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, p, "1234"); err != nil {
		t.Fatal(err)
	}
	dev := addBrowser(t, d, 0)
	var user int64
	d.QueryRow(`SELECT user_id FROM devices WHERE id = ?`, dev).Scan(&user)
	for i := 0; i < 4; i++ {
		if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	// Signed out (device gone) and in again on a new device.
	if _, err := d.Exec(`DELETE FROM devices WHERE id = ?`, dev); err != nil {
		t.Fatal(err)
	}
	dev = addBrowser(t, d, user)
	if _, err := s.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrPINLocked) {
		t.Fatalf("5th wrong PIN on a new device: %v, want the lock", err)
	}
	c.add(2 * time.Minute) // past the in-memory window; the lock is 1 minute
	s2 := New(d, c.now)    // a restart
	dev = addBrowser(t, d, user)
	for i := 0; i < 4; i++ {
		if _, err := s2.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("after restart, attempt %d: %v", i+1, err)
		}
	}
	if _, err := s2.SelectProfile(ctx, dev, p, "0000"); !errors.Is(err, ErrPINLocked) {
		t.Fatalf("10th wrong PIN: %v, want the (longer) lock", err)
	}
	if _, err := s2.SelectProfile(ctx, dev, p, "1234"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("right PIN while locked: %v", err)
	}
	// Another user has a count of its own; TVs keep counting per device.
	if _, err := s2.SelectProfile(ctx, addBrowser(t, d, 0), p, "1234"); err != nil {
		t.Fatalf("other user: %v", err)
	}
	_, tv := pairDevice(t, s2, "tv")
	if _, err := s2.SelectProfile(ctx, tv, p, "1234"); err != nil {
		t.Fatalf("TV: %v", err)
	}
	// A new PIN resets the users' counts too (after the in-memory window).
	if err := s2.SetPIN(ctx, p, "4321"); err != nil {
		t.Fatal(err)
	}
	c.add(time.Minute)
	if _, err := s2.SelectProfile(ctx, dev, p, "4321"); err != nil {
		t.Fatalf("after a new PIN: %v", err)
	}
}
