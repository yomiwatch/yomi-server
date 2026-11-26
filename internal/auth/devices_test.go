package auth

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestLocalCodeApproveExchange(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	code, exp, err := s.RequestLocalCode(ctx, "Living room", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 || strings.Trim(code, "ABCDEFGHJKMNPQRSTUVWXYZ23456789") != "" {
		t.Fatalf("code %q not in the Connect alphabet", code)
	}
	if want := c.now().Add(10 * time.Minute); !exp.Equal(want) {
		t.Fatalf("expires %v, want %v", exp, want)
	}
	// Input with lower case and a space must work too.
	in := strings.ToLower(code[:3] + " " + code[3:])
	if err := s.Approve(ctx, in, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, in, "", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok, "yd_") || len(tok) != 3+43 {
		t.Fatalf("token %q has the wrong shape", tok)
	}
	var name, hash string
	if err := d.QueryRow(`SELECT name, token_hash FROM devices`).Scan(&name, &hash); err != nil {
		t.Fatal(err)
	}
	if name != "Living room" {
		t.Errorf("name %q", name)
	}
	if hash == tok || len(hash) != 64 {
		t.Errorf("token not stored as sha256 hex: %q", hash)
	}
	// Single use.
	if _, err := s.Exchange(ctx, code, "x", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("exchanging a second time: %v", err)
	}
}

func TestUnapprovedLocalCodeFails(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, "tv", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, code, "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("unapproved code: %v", err)
	}
}

func TestConnectClaimExchangesOnce(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "k7p 4qx", "tv", "10.0.0.1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("second time: %v", err)
	}
}

func TestConnectClaimExpiryCappedAt10Min(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(time.Hour), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatal(err)
	}
	c.add(10*time.Minute + time.Second)
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("after 10 min: %v", err)
	}
}

func TestExpiredCodeFails(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	code, _, _ := s.RequestLocalCode(ctx, "tv", "")
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(2*time.Minute), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatal(err)
	}
	c.add(10*time.Minute + time.Second)
	if _, err := s.Exchange(ctx, code, "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expired local: %v", err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expired connect: %v", err)
	}
}

func TestGenericErrorUnknownVsExpired(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	code, _, _ := s.RequestLocalCode(ctx, "tv", "")
	s.Approve(ctx, code, PairingTarget{HouseholdID: 1})
	c.add(11 * time.Minute)
	_, errExpired := s.Exchange(ctx, code, "tv", "10.0.0.1", "")
	_, errUnknown := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.1", "")
	_, errGarbage := s.Exchange(ctx, "!!", "tv", "10.0.0.1", "")
	code2, _, _ := s.RequestLocalCode(ctx, "tv", "")
	_, errUnapproved := s.Exchange(ctx, code2, "tv", "10.0.0.1", "")
	for _, e := range []error{errExpired, errUnknown, errGarbage, errUnapproved} {
		if e == nil || e.Error() != errUnknown.Error() || !errors.Is(e, ErrInvalidCode) {
			t.Fatalf("error messages differ: %v / %v / %v / %v", errExpired, errUnknown, errGarbage, errUnapproved)
		}
	}
}

func TestApproveOnlyLocalUnexpired(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.Approve(ctx, "ZZZZZZ", PairingTarget{HouseholdID: 1}); err == nil {
		t.Error("unknown code approved")
	}
	s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, "")
	if err := s.Approve(ctx, "K7P4QX", PairingTarget{HouseholdID: 1}); err == nil {
		t.Error("connect code approved via Approve")
	}
	code, _, _ := s.RequestLocalCode(ctx, "tv", "")
	c.add(11 * time.Minute)
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err == nil {
		t.Error("expired code approved")
	}
}

func TestExchangeRateLimitPerIP(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	for i := 0; i < 10; i++ {
		if _, err := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.9", ""); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	// 11th attempt: blocked, even with a valid code.
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.9", ""); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("11th attempt: %v", err)
	}
	// Another IP has its own counter.
	if _, err := s.Exchange(ctx, "ZZZZZZ", "tv", "10.0.0.8", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("other IP: %v", err)
	}
	c.add(time.Minute)
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.9", ""); err != nil {
		t.Fatalf("after a minute: %v", err)
	}
}

func TestRemovedDeviceTokensRejected(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	tok, devID := pairDevice(t, s, "tv")
	p := addProfile(t, d, "A")
	sess, err := s.SelectProfile(ctx, devID, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDevice(ctx, devID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, tok); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("device token after removal: %v", err)
	}
	if _, err := s.AuthenticateToken(ctx, sess); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("session token after removal: %v", err)
	}
}

func TestUsedCodeStaysUsedAfterDeviceRemoved(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	s.RecordConnectClaim(ctx, "K7P4QX", s.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, "")
	tok, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := s.AuthenticateToken(ctx, tok)
	if err := s.RemoveDevice(ctx, id.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("code usable again after removing the device: %v", err)
	}
}

func TestLastSeenThrottled(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	tok, devID := pairDevice(t, s, "tv")
	seen := func() int64 {
		var v int64
		d.QueryRow(`SELECT last_seen FROM devices WHERE id=?`, devID).Scan(&v)
		return v
	}
	first := seen()
	c.add(30 * time.Second)
	s.AuthenticateToken(ctx, tok)
	s.WaitTouches()
	if seen() != first {
		t.Fatal("last_seen updated within a minute")
	}
	c.add(31 * time.Second)
	s.AuthenticateToken(ctx, tok)
	s.WaitTouches() // written in the background
	if seen() != c.now().Unix() {
		t.Fatalf("last_seen not updated: %d", seen())
	}
}

func TestUsedLongExpiredCodeCanBeClaimedAgain(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.0.1", ""); err != nil {
		t.Fatal(err)
	}
	// Shortly after expiry a used code is kept (and blocks).
	c.add(10 * time.Minute)
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, ""); err == nil {
		t.Fatal("used code claimed again immediately")
	}
	c.add(time.Hour)
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, ""); err != nil {
		t.Fatalf("long expired used code blocks a new claim: %v", err)
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv2", "10.0.0.1", ""); err != nil {
		t.Fatalf("exchange new claim: %v", err)
	}
}

func TestRecordConnectClaimErrors(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "!!", c.now().Add(time.Minute), PairingTarget{HouseholdID: 1}, ""); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("invalid code: %v", err)
	}
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(-time.Second), PairingTarget{HouseholdID: 1}, ""); !errors.Is(err, ErrCodeExpired) {
		t.Errorf("expired: %v", err)
	}
	code, _, err := s.RequestLocalCode(ctx, "tv", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectClaim(ctx, code, c.now().Add(time.Minute), PairingTarget{HouseholdID: 1}, ""); !errors.Is(err, ErrCodeInUse) {
		t.Errorf("local code: %v", err)
	}
}

// TestLookupDoesNotWaitForWriter: a token check with a stale last_seen
// answers while the writer is busy; the touch lands afterwards.
func TestLookupDoesNotWaitForWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	rd, err := db.OpenReader(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rd.Close() })
	c := &clock{t: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)}
	s := New(d, c.now)
	s.SetReader(rd)
	tok, devID := pairDevice(t, s, "tv")
	c.add(2 * time.Minute)

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.AuthenticateToken(context.Background(), tok); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		tx.Rollback()
		t.Fatal("token check waited for the writer to touch last_seen")
	}
	tx.Rollback()
	s.WaitTouches()
	var seen int64
	d.QueryRow(`SELECT last_seen FROM devices WHERE id = ?`, devID).Scan(&seen)
	if seen != c.now().Unix() {
		t.Fatalf("last_seen = %d; want %d", seen, c.now().Unix())
	}
}

func TestBoundCodeNeedsTheSecret(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, "tv", SecretHash("tv-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	// Someone who only saw the code on screen.
	for _, secret := range []string{"", "guess", strings.Repeat("x", 1000)} {
		if _, err := s.Exchange(ctx, code, "", "10.0.0.9", secret); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("secret %.10q: %v, want ErrInvalidCode", secret, err)
		}
	}
	// The failed attempts leave the code to the TV.
	if _, err := s.Exchange(ctx, code, "", "10.0.0.1", "tv-secret"); err != nil {
		t.Fatal(err)
	}
}

func TestBoundConnectCodeNeedsTheSecret(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	if err := s.RecordConnectClaim(ctx, "BND234", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: 1}, SecretHash("tv-secret")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, "BND234", "", "10.0.0.9", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("without secret: %v", err)
	}
	if _, err := s.Exchange(ctx, "BND234", "", "10.0.0.1", "tv-secret"); err != nil {
		t.Fatal(err)
	}
}

func TestUnboundCodeIgnoresSecret(t *testing.T) {
	s, _, _ := newTest(t)
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, "old tv", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, code, "", "10.0.0.1", "anything"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidSecretHash(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	short := SecretHash("x")[:42]
	for _, h := range []string{"abc", short, SecretHash("x") + "=", strings.Repeat("!", 43), SecretHash("x") + "AA"} {
		if _, _, err := s.RequestLocalCode(ctx, "tv", h); !errors.Is(err, ErrInvalidSecretHash) {
			t.Errorf("RequestLocalCode(%q): %v", h, err)
		}
		if err := s.RecordConnectClaim(ctx, "ABC234", c.now().Add(time.Minute), PairingTarget{HouseholdID: 1}, h); !errors.Is(err, ErrInvalidSecretHash) {
			t.Errorf("RecordConnectClaim(%q): %v", h, err)
		}
	}
	if got := SecretHash("abc"); got != "ungWv48Bz-pBQUDeXa4iI7ADYaOWF3qctBD_YfIAFa0" {
		t.Errorf("SecretHash(abc) = %q", got)
	}
}

func TestExchangeGlobalFailureCap(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	for i := 0; i < 60; i++ {
		if _, err := s.Exchange(ctx, "K7P4QX", "tv", fmt.Sprint("10.0.1.", i), ""); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.2.1", ""); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("got %v", err)
	}
	c.add(time.Minute)
	if _, err := s.Exchange(ctx, "K7P4QX", "tv", "10.0.2.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("a minute later: %v", err)
	}
}

func TestApprovePendingRefusesApproved(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	r, err := d.Exec(`INSERT INTO households(name, created_at) VALUES('B', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := r.LastInsertId()
	code, _, err := s.RequestLocalCode(ctx, "Living room", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApprovePending(ctx, code, PairingTarget{HouseholdID: b}); !errors.Is(err, ErrCodeAlreadyApproved) {
		t.Fatalf("ApprovePending on an approved code: %v, want ErrCodeAlreadyApproved", err)
	}
	if _, err := s.Exchange(ctx, code, "", "10.0.0.1", ""); err != nil {
		t.Fatal(err)
	}
	var hh int64
	if err := d.QueryRow(`SELECT household_id FROM devices`).Scan(&hh); err != nil {
		t.Fatal(err)
	}
	if hh != 1 {
		t.Fatalf("device in household %d, want the first approval's (1)", hh)
	}
	// Unknown, malformed and used codes are not approvable.
	for _, c := range []string{"ZZZZZZ", "K7MQ2", code} {
		if err := s.ApprovePending(ctx, c, PairingTarget{HouseholdID: b}); !errors.Is(err, ErrCodeNotApprovable) {
			t.Errorf("ApprovePending(%q): %v, want ErrCodeNotApprovable", c, err)
		}
	}
}

func TestApprovePendingApprovesNewCode(t *testing.T) {
	s, _, c := newTest(t)
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, "Living room", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApprovePending(ctx, strings.ToLower(code[:3]+"-"+code[3:]), PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, code, "", "10.0.0.1", ""); err != nil {
		t.Fatal(err)
	}
	expired, _, err := s.RequestLocalCode(ctx, "Kitchen", "")
	if err != nil {
		t.Fatal(err)
	}
	c.add(11 * time.Minute)
	if err := s.ApprovePending(ctx, expired, PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrCodeNotApprovable) {
		t.Fatalf("expired code: %v", err)
	}
}
