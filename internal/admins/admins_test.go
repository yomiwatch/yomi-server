package admins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestMain(m *testing.M) {
	PasswordIterations = 1000 // fast tests; TestPasswordIterationsDefault checks the real value
	os.Exit(m.Run())
}

// clock is a fake, settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	return New(d, c.now), c
}

func mustCreate(t *testing.T, s *Store, username string) Admin {
	t.Helper()
	a, err := s.Create(context.Background(), username, "secret-password", false)
	if err != nil {
		t.Fatalf("create %q: %v", username, err)
	}
	return a
}

func TestPasswordIterationsDefault(t *testing.T) {
	if DefaultPasswordIterations != 600000 {
		t.Fatalf("PBKDF2 iterations = %d, want 600000", DefaultPasswordIterations)
	}
	h, err := HashPassword("secret-password")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$") {
		t.Fatalf("hash format = %q", h)
	}
	if !CheckPassword(h, "secret-password") || CheckPassword(h, "other-password") {
		t.Fatal("password check is wrong")
	}
	if strings.Contains(h, "secret") {
		t.Fatal("password stored readably")
	}
}

func TestCreateFirstOnlyOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a, err := s.CreateFirst(ctx, "Jesse", "secret-password")
	if err != nil {
		t.Fatal(err)
	}
	if a.Username != "jesse" || a.MustChangePassword || a.ID == 0 {
		t.Fatalf("admin = %+v", a)
	}
	if _, err := s.CreateFirst(ctx, "other", "secret-password"); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("second CreateFirst: err = %v, want ErrAlreadySetUp", err)
	}

	s2, _ := newStore(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, already := 0, 0
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s2.CreateFirst(ctx, fmt.Sprintf("admin%d", i), "secret-password")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrAlreadySetUp):
				already++
			default:
				t.Errorf("CreateFirst: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || already != 9 {
		t.Fatalf("concurrent CreateFirst: %d succeeded, %d already set up", ok, already)
	}
	if n, err := s2.Count(ctx); err != nil || n != 1 {
		t.Fatalf("count = %d, %v; want 1", n, err)
	}
}

func TestCreateRules(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	mustCreate(t, s, "jesse")
	if _, err := s.Create(ctx, " JESSE ", "secret-password", false); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate: err = %v, want ErrUsernameTaken", err)
	}
	if _, err := s.Create(ctx, "anna", "short", false); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short: err = %v", err)
	}
	if _, err := s.Create(ctx, "anna", strings.Repeat("x", 1025), false); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("long: err = %v", err)
	}
	if _, err := s.CreateFirst(ctx, "anna", "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("CreateFirst short: err = %v", err)
	}
	a, err := s.Create(ctx, "anna", "secret-password", true)
	if err != nil || !a.MustChangePassword {
		t.Fatalf("create with must-change: %+v, %v", a, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].Username != "anna" || list[1].Username != "jesse" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := s.Get(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get unknown: err = %v", err)
	}
}

func TestAuthenticate(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	created := mustCreate(t, s, "jesse")
	if created.LastLoginAt != nil {
		t.Fatal("new admin has a last login")
	}
	c.advance(time.Hour)
	a, err := s.Authenticate(ctx, " Jesse ", "secret-password")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != created.ID || a.Username != "jesse" {
		t.Fatalf("admin = %+v", a)
	}
	if a.LastLoginAt == nil || !a.LastLoginAt.Equal(c.now()) {
		t.Fatalf("last login = %v, want %v", a.LastLoginAt, c.now())
	}
	got, err := s.Get(ctx, a.ID)
	if err != nil || got.LastLoginAt == nil || !got.LastLoginAt.Equal(c.now()) {
		t.Fatalf("stored last login = %+v, %v", got, err)
	}
	if _, err := s.Authenticate(ctx, "jesse", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v", err)
	}
	if _, err := s.Authenticate(ctx, "nobody", "secret-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: err = %v", err)
	}
	if _, err := s.Authenticate(ctx, "x", "secret-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("invalid username: err = %v", err)
	}
}

func TestUsernameRules(t *testing.T) {
	for _, bad := range []string{"a", "Jé", strings.Repeat("a", 33), "", "  ", "a b", "jesse!"} {
		if _, err := NormalizeUsername(bad); !errors.Is(err, ErrInvalidUsername) {
			t.Errorf("NormalizeUsername(%q): err = %v, want ErrInvalidUsername", bad, err)
		}
	}
	for in, want := range map[string]string{"jesse.v-2": "jesse.v-2", " Jesse ": "jesse", "ab": "ab", strings.Repeat("a", 32): strings.Repeat("a", 32), "a_b": "a_b"} {
		got, err := NormalizeUsername(in)
		if err != nil || got != want {
			t.Errorf("NormalizeUsername(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	s, _ := newStore(t)
	if _, err := s.Create(context.Background(), "a", "secret-password", false); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("Create: err = %v", err)
	}
}

func TestDeleteRules(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a := mustCreate(t, s, "anna")
	if err := s.Delete(ctx, a.ID, a.ID); !errors.Is(err, ErrCannotDeleteSelf) {
		t.Fatalf("self: err = %v", err)
	}
	if err := s.Delete(ctx, 999, a.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last: err = %v", err)
	}
	b := mustCreate(t, s, "bert")
	if err := s.Delete(ctx, a.ID, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: err = %v", err)
	}
	tok, err := s.NewSession(ctx, b.ID, "ua", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionAdmin(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("session of deleted admin: err = %v", err)
	}

	// Two admins deleting each other at the same time: one must remain.
	for range 5 {
		s, _ := newStore(t)
		x := mustCreate(t, s, "xavier")
		y := mustCreate(t, s, "yvonne")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		go func() { defer wg.Done(); errs[0] = s.Delete(ctx, x.ID, y.ID) }()
		go func() { defer wg.Done(); errs[1] = s.Delete(ctx, y.ID, x.ID) }()
		wg.Wait()
		n, err := s.Count(ctx)
		if err != nil || n != 1 {
			t.Fatalf("after cross delete: count = %d, %v; errs = %v", n, err, errs)
		}
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("exactly one delete must succeed: %v", errs)
		}
		for _, e := range errs {
			if e != nil && !errors.Is(e, ErrLastAdmin) {
				t.Fatalf("unexpected error %v", e)
			}
		}
	}
}

var tempPasswordRE = regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+-[0-9]{2}$`)

func TestResetPassword(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a := mustCreate(t, s, "jesse")
	tok1, _ := s.NewSession(ctx, a.ID, "one", false)
	tok2, _ := s.NewSession(ctx, a.ID, "two", true)

	tmp, err := s.ResetPassword(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !tempPasswordRE.MatchString(tmp) {
		t.Fatalf("temporary password %q has the wrong form", tmp)
	}
	for _, tok := range []string{tok1, tok2} {
		if _, _, err := s.SessionAdmin(ctx, tok); !errors.Is(err, ErrNoSession) {
			t.Fatalf("old session still works: %v", err)
		}
	}
	if _, err := s.Authenticate(ctx, "jesse", "secret-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: err = %v", err)
	}
	got, err := s.Authenticate(ctx, "jesse", tmp)
	if err != nil {
		t.Fatal(err)
	}
	if !got.MustChangePassword {
		t.Fatal("must change password not set")
	}

	tmp2, err := s.ResetPasswordByName(ctx, " JESSE ")
	if err != nil || !tempPasswordRE.MatchString(tmp2) {
		t.Fatalf("by name: %q, %v", tmp2, err)
	}
	if _, err := s.Authenticate(ctx, "jesse", tmp2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResetPasswordByName(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown name: err = %v", err)
	}
	if _, err := s.ResetPassword(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: err = %v", err)
	}
}

func TestTemporaryPassword(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range words {
		if !regexp.MustCompile(`^[a-z]{3,8}$`).MatchString(w) {
			t.Errorf("word %q is not short lowercase", w)
		}
		if seen[w] {
			t.Errorf("duplicate word %q", w)
		}
		seen[w] = true
	}
	if len(words) < 256 {
		t.Fatalf("%d words, want at least 256", len(words))
	}
	distinct := map[string]bool{}
	for range 50 {
		p, err := TemporaryPassword()
		if err != nil || !tempPasswordRE.MatchString(p) {
			t.Fatalf("TemporaryPassword() = %q, %v", p, err)
		}
		distinct[p] = true
	}
	if len(distinct) < 45 {
		t.Fatalf("only %d distinct passwords out of 50", len(distinct))
	}
}

func TestChangePassword(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a, err := s.Create(ctx, "jesse", "secret-password", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, a.ID, "wrong-password", "new-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current: err = %v", err)
	}
	if err := s.ChangePassword(ctx, a.ID, "secret-password", "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short: err = %v", err)
	}
	if err := s.ChangePassword(ctx, a.ID, "secret-password", strings.Repeat("x", 1025)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("long: err = %v", err)
	}
	// A forced change cannot keep the (temporary) password.
	if err := s.ChangePassword(ctx, a.ID, "secret-password", "secret-password"); !errors.Is(err, ErrPasswordUnchanged) {
		t.Fatalf("unchanged: err = %v", err)
	}
	if got, _ := s.Get(ctx, a.ID); !got.MustChangePassword {
		t.Fatal("failed change cleared must-change")
	}
	if err := s.ChangePassword(ctx, a.ID, "secret-password", "new-password"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, a.ID)
	if err != nil || got.MustChangePassword {
		t.Fatalf("after change: %+v, %v", got, err)
	}
	if _, err := s.Authenticate(ctx, "jesse", "new-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "jesse", "secret-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: err = %v", err)
	}
	if err := s.ChangePassword(ctx, 999, "x", "new-password"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown admin: err = %v", err)
	}
}

func TestLockout(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	mustCreate(t, s, "jesse")
	mustCreate(t, s, "anna")
	for i := range 10 {
		if _, err := s.Authenticate(ctx, "jesse", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("failure %d: err = %v", i+1, err)
		}
		c.advance(time.Minute)
	}
	if _, err := s.Authenticate(ctx, "Jesse", "secret-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after 10 failures: err = %v, want ErrTooManyAttempts", err)
	}
	// Another user is not affected, and a success there does not unlock jesse.
	if _, err := s.Authenticate(ctx, "anna", "secret-password"); err != nil {
		t.Fatalf("other user: %v", err)
	}
	if _, err := s.Authenticate(ctx, "jesse", "secret-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("still locked: err = %v", err)
	}
	c.advance(5 * time.Minute) // 15 min after the first failure
	if _, err := s.Authenticate(ctx, "jesse", "secret-password"); err != nil {
		t.Fatalf("after the window: %v", err)
	}

	// Unknown usernames are locked the same way.
	for range 10 {
		s.Authenticate(ctx, "ghost", "wrong-password")
	}
	if _, err := s.Authenticate(ctx, "ghost", "wrong-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("unknown user: err = %v, want ErrTooManyAttempts", err)
	}
}

func TestLockoutMapBounded(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	if s.lock.cap != maxLockoutKeys || maxLockoutKeys != 10000 {
		t.Fatalf("cap = %d, want 10000", s.lock.cap)
	}
	s.lock.cap = 100
	for i := range 150 {
		s.Authenticate(ctx, fmt.Sprintf("user%d", i), "wrong-password")
	}
	if n := s.lock.len(); n > 100 {
		t.Fatalf("lockout map has %d keys, cap 100", n)
	}
	c.advance(lockoutWindow)
	s.Authenticate(ctx, "someone", "wrong-password")
	if n := s.lock.len(); n != 1 {
		t.Fatalf("expired entries not pruned: %d keys", n)
	}
}

func TestLockoutConcurrent(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	// A slower hash widens the window between the lockout check and the
	// recorded failure.
	old := PasswordIterations
	PasswordIterations = 100000
	mustCreate(t, s, "jesse")
	PasswordIterations = old

	var wg sync.WaitGroup
	var mu sync.Mutex
	invalid, tooMany := 0, 0
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Authenticate(ctx, "jesse", "wrong-password")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrInvalidCredentials):
				invalid++
			case errors.Is(err, ErrTooManyAttempts):
				tooMany++
			default:
				t.Errorf("Authenticate: %v", err)
			}
		}()
	}
	wg.Wait()
	if invalid > lockoutMax || invalid+tooMany != 30 {
		t.Fatalf("%d ErrInvalidCredentials, %d ErrTooManyAttempts; want at most %d invalid", invalid, tooMany, lockoutMax)
	}
	if _, err := s.Authenticate(ctx, "jesse", "secret-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after concurrent failures: err = %v, want ErrTooManyAttempts", err)
	}
}

func TestOverlongPassword(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	mustCreate(t, s, "jesse")
	long := strings.Repeat("x", MaxPasswordLen+1)
	for _, u := range []string{"jesse", "nobody"} {
		if _, err := s.Authenticate(ctx, u, long); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("%s: err = %v, want ErrInvalidCredentials", u, err)
		}
	}
}

func TestLockoutEvictionKeepsLocked(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	s.lock.cap = 3
	lockUser := func(u string) {
		for range lockoutMax {
			s.Authenticate(ctx, u, "wrong-password")
		}
	}
	lockUser("locked1")
	lockUser("locked2")
	s.Authenticate(ctx, "unlocked", "wrong-password")
	c.advance(time.Minute)

	// Full: the unlocked entry is evicted, not a locked one.
	s.Authenticate(ctx, "newcomer", "wrong-password")
	lockUser("newcomer")
	for _, u := range []string{"locked1", "locked2", "newcomer"} {
		if _, err := s.Authenticate(ctx, u, "wrong-password"); !errors.Is(err, ErrTooManyAttempts) {
			t.Fatalf("%s: err = %v, want ErrTooManyAttempts", u, err)
		}
	}
	// All entries locked: a new name is allowed but not tracked.
	for range lockoutMax + 2 {
		if _, err := s.Authenticate(ctx, "extra", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("extra: err = %v, want ErrInvalidCredentials", err)
		}
	}
	if n := s.lock.len(); n != 3 {
		t.Fatalf("lockout map has %d keys, want 3", n)
	}
	if _, err := s.Authenticate(ctx, "locked1", "wrong-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("locked1 evicted: err = %v", err)
	}
}

func TestDummyHashEager(t *testing.T) {
	s, _ := newStore(t)
	if !strings.HasPrefix(s.dummyHash, "pbkdf2-sha256$") {
		t.Fatalf("dummy hash not built in New: %q", s.dummyHash)
	}
	if !strings.HasPrefix(fallbackDummyHash, "pbkdf2-sha256$600000$") {
		t.Fatalf("fallback dummy hash = %q", fallbackDummyHash)
	}
}

func TestLockoutPerSource(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	id := mustCreate(t, s, "jesse").ID
	for range lockoutMax {
		s.AuthenticateFrom(ctx, "10.0.0.66", "jesse", "wrong-password")
	}
	if _, err := s.AuthenticateFrom(ctx, "10.0.0.66", "jesse", "secret-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("guessing address: err = %v, want ErrTooManyAttempts", err)
	}
	// Someone guessing from one address does not lock the owner out elsewhere.
	if _, err := s.AuthenticateFrom(ctx, "10.0.0.2", "jesse", "secret-password"); err != nil {
		t.Fatalf("other address: %v", err)
	}
	// A password reset lifts the lock for every address.
	if _, err := s.ResetPassword(ctx, id); err != nil {
		t.Fatal(err)
	}
	if n := s.lock.len(); n != 0 {
		t.Fatalf("lockout entries after reset: %d", n)
	}
}
