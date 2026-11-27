package accounts

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	PasswordIterations = 1000 // fast tests; TestPasswordIterationsDefault checks the real value
	os.Exit(m.Run())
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

func TestCheckLen(t *testing.T) {
	if err := CheckLen("1234567", 8); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("7 chars, min 8: %v", err)
	}
	if err := CheckLen("12345678", 8); err != nil {
		t.Fatalf("8 chars, min 8: %v", err)
	}
	if err := CheckLen("123456789", 10); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("9 chars, min 10: %v", err)
	}
	if err := CheckLen(strings.Repeat("é", 8), 8); err != nil {
		t.Fatalf("8 runes: %v", err)
	}
	if err := CheckLen(strings.Repeat("x", MaxPasswordLen), 8); err != nil {
		t.Fatalf("max length: %v", err)
	}
	if err := CheckLen(strings.Repeat("x", MaxPasswordLen+1), 8); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("too long: %v", err)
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
}

func TestTokens(t *testing.T) {
	a, err := NewToken()
	if err != nil || len(a) != 43 {
		t.Fatalf("NewToken = %q, %v", a, err)
	}
	b, _ := NewToken()
	if a == b {
		t.Fatal("tokens repeat")
	}
	if h := HashSecret(a); h == a || len(h) != 64 || h != HashSecret(a) {
		t.Fatalf("HashSecret = %q", h)
	}
}

func TestDummyHash(t *testing.T) {
	h := DummyHash()
	if !strings.HasPrefix(h, "pbkdf2-sha256$") || h != DummyHash() {
		t.Fatalf("dummy hash = %q", h)
	}
	if !CheckPassword(h, "not-a-real-password") {
		t.Fatal("dummy hash is not a valid hash")
	}
	if !strings.HasPrefix(fallbackDummyHash, "pbkdf2-sha256$600000$") {
		t.Fatalf("fallback dummy hash = %q", fallbackDummyHash)
	}
}

const (
	testMax    = 10
	testWindow = 15 * time.Minute
)

var t0 = time.Unix(1_800_000_000, 0)

func fail(l *Lockout, user, source string, now time.Time) Reservation {
	r := l.Reserve(user, source, now)
	l.Finish(r, Failed, now)
	return r
}

func TestLockoutBasics(t *testing.T) {
	l := NewLockout(testMax, testWindow, 100)
	for i := range testMax {
		if r := fail(l, "jesse", "", t0.Add(time.Duration(i)*time.Minute)); r.Refused() {
			t.Fatalf("failure %d refused", i+1)
		}
	}
	now := t0.Add(testMax * time.Minute)
	if !l.Reserve("jesse", "", now).Refused() {
		t.Fatal("not refused after max failures")
	}
	if l.Reserve("anna", "", now).Refused() {
		t.Fatal("other user refused")
	}
	// success for another source does not unlock
	r := l.Reserve("jesse", "other", now)
	l.Finish(r, Succeeded, now)
	if !l.Reserve("jesse", "", now).Refused() {
		t.Fatal("success elsewhere unlocked")
	}
	if l.Reserve("jesse", "", t0.Add(testWindow)).Refused() {
		t.Fatal("still refused after the window")
	}
}

func TestLockedReportsCurrentLockout(t *testing.T) {
	l := NewLockout(testMax, testWindow, 100)
	if l.Locked("jesse", t0) {
		t.Fatal("locked without failures")
	}
	for range testMax - 1 {
		fail(l, "jesse", "10.0.0.1", t0)
	}
	if l.Locked("jesse", t0) {
		t.Fatal("locked after max-1 failures")
	}
	fail(l, "jesse", "10.0.0.1", t0.Add(14*time.Minute))
	if !l.Locked("jesse", t0.Add(14*time.Minute)) {
		t.Fatal("not locked after max failures")
	}
	if l.Locked("anna", t0.Add(14*time.Minute)) {
		t.Fatal("other user locked")
	}
	l.Reset("jesse")
	if l.Locked("jesse", t0.Add(14*time.Minute)) {
		t.Fatal("locked after Reset")
	}
	for range testMax {
		fail(l, "jesse", "10.0.0.2", t0)
	}
	if !l.Locked("jesse", t0.Add(testWindow-time.Second)) {
		t.Fatal("not locked from another source")
	}
	if l.Locked("jesse", t0.Add(testWindow)) {
		t.Fatal("still locked after the window")
	}
}

func TestLockoutMapBounded(t *testing.T) {
	l := NewLockout(testMax, testWindow, 100)
	for i := range 150 {
		fail(l, fmt.Sprintf("user%d", i), "", t0)
	}
	if n := l.Len(); n > 100 {
		t.Fatalf("lockout map has %d keys, cap 100", n)
	}
	fail(l, "someone", "", t0.Add(testWindow))
	if n := l.Len(); n != 1 {
		t.Fatalf("expired entries not pruned: %d keys", n)
	}
}

func TestLockoutConcurrentReservations(t *testing.T) {
	l := NewLockout(testMax, testWindow, 100)
	// In-flight attempts count towards the maximum.
	var open []Reservation
	for range testMax {
		r := l.Reserve("jesse", "", t0)
		if r.Refused() {
			t.Fatal("refused early")
		}
		open = append(open, r)
	}
	if !l.Reserve("jesse", "", t0).Refused() {
		t.Fatal("attempt beyond max in flight not refused")
	}
	for _, r := range open {
		l.Finish(r, Aborted, t0)
	}
	if l.Reserve("jesse", "", t0).Refused() {
		t.Fatal("aborted attempts counted")
	}
}

func TestLockoutEvictionKeepsLocked(t *testing.T) {
	l := NewLockout(testMax, testWindow, 3)
	lockUser := func(u string) {
		for range testMax {
			fail(l, u, "", t0)
		}
	}
	lockUser("locked1")
	lockUser("locked2")
	fail(l, "unlocked", "", t0)
	now := t0.Add(time.Minute)

	// Full: the unlocked entry is evicted, not a locked one.
	fail(l, "newcomer", "", now)
	for range testMax - 1 {
		fail(l, "newcomer", "", now)
	}
	for _, u := range []string{"locked1", "locked2", "newcomer"} {
		if !l.Reserve(u, "", now).Refused() {
			t.Fatalf("%s not refused", u)
		}
	}
	// All entries locked: a new name is allowed but not tracked.
	for range testMax + 2 {
		if l.Reserve("extra", "", now).Refused() {
			t.Fatal("extra refused")
		}
		fail(l, "extra", "", now)
	}
	if n := l.Len(); n != 3 {
		t.Fatalf("lockout map has %d keys, want 3", n)
	}
}

func TestLockoutPerSource(t *testing.T) {
	l := NewLockout(testMax, testWindow, 100)
	for range testMax {
		fail(l, "jesse", "10.0.0.66", t0)
	}
	if !l.Reserve("jesse", "10.0.0.66", t0).Refused() {
		t.Fatal("guessing address not refused")
	}
	r := l.Reserve("jesse", "10.0.0.2", t0)
	if r.Refused() {
		t.Fatal("other address refused")
	}
	l.Finish(r, Succeeded, t0)
	l.Reset("jesse")
	if n := l.Len(); n != 0 {
		t.Fatalf("entries after reset: %d", n)
	}
}

var tempPasswordRE = regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+-\d{2}$`)

func TestTemporaryPasswordShape(t *testing.T) {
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
