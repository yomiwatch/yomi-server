package admins

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestSessionBasics(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	a := mustCreate(t, s, "jesse")
	tok, err := s.NewSession(ctx, a.ID, "Firefox", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 {
		t.Fatalf("token %q: want 32 bytes base64url", tok)
	}
	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT token_hash FROM admin_sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == tok || stored != accounts.HashSecret(tok) {
		t.Fatal("token must be stored as its sha256")
	}
	got, sess, err := s.SessionAdmin(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || sess.AdminID != a.ID || sess.UserAgent != "Firefox" || !sess.StaySignedIn || !sess.CreatedAt.Equal(c.now()) {
		t.Fatalf("admin %+v, session %+v", got, sess)
	}
	for _, bad := range []string{"", "nope", tok + "x"} {
		if _, _, err := s.SessionAdmin(ctx, bad); !errors.Is(err, ErrNoSession) {
			t.Fatalf("token %q: err = %v", bad, err)
		}
	}
	if err := s.RevokeToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionAdmin(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("revoked: err = %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	a := mustCreate(t, s, "jesse")

	short, _ := s.NewSession(ctx, a.ID, "", false)
	stay, _ := s.NewSession(ctx, a.ID, "", true)
	unused, _ := s.NewSession(ctx, a.ID, "", false)

	c.advance(11 * time.Hour)
	if _, sess, err := s.SessionAdmin(ctx, short); err != nil {
		t.Fatalf("at 11 h: %v", err)
	} else if !sess.LastSeenAt.Equal(c.now()) {
		t.Fatalf("last seen = %v, want %v", sess.LastSeenAt, c.now())
	}
	s.WaitTouches()      // last_seen_at is written in the background
	c.advance(time.Hour) // 12 h after creation, 1 h after last use
	if _, _, err := s.SessionAdmin(ctx, unused); !errors.Is(err, ErrNoSession) {
		t.Fatalf("unused at 12 h: err = %v", err)
	}
	if _, _, err := s.SessionAdmin(ctx, short); err != nil {
		t.Fatalf("used at 11 h, now 12 h: %v", err)
	}
	c.advance(12 * time.Hour) // 12 h after last use
	if _, _, err := s.SessionAdmin(ctx, short); !errors.Is(err, ErrNoSession) {
		t.Fatalf("12 h after last use: err = %v", err)
	}
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_sessions`).Scan(&n)
	if n != 1 {
		t.Fatalf("expired rows not deleted: %d rows", n)
	}

	c.advance(30*24*time.Hour - 24*time.Hour - time.Second) // just before 30 days
	if _, _, err := s.SessionAdmin(ctx, stay); err != nil {
		t.Fatalf("stay just before 30 days: %v", err)
	}
	c.advance(time.Second)
	if _, _, err := s.SessionAdmin(ctx, stay); !errors.Is(err, ErrNoSession) {
		t.Fatalf("stay at 30 days: err = %v", err)
	}
}

func TestSessionTouchAtMostOncePerMinute(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	a := mustCreate(t, s, "jesse")
	tok, _ := s.NewSession(ctx, a.ID, "", false)
	start := c.now()
	c.advance(30 * time.Second)
	if _, sess, _ := s.SessionAdmin(ctx, tok); !sess.LastSeenAt.Equal(start) {
		t.Fatalf("touched within a minute: %v", sess.LastSeenAt)
	}
	c.advance(30 * time.Second)
	if _, sess, _ := s.SessionAdmin(ctx, tok); !sess.LastSeenAt.Equal(c.now()) {
		t.Fatalf("not touched after a minute: %v", sess.LastSeenAt)
	}
}

func TestNewSessionDeletesExpired(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	a := mustCreate(t, s, "jesse")
	s.NewSession(ctx, a.ID, "", false)
	c.advance(13 * time.Hour)
	s.NewSession(ctx, a.ID, "", false)
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_sessions`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
}

func TestRevokeOthers(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a := mustCreate(t, s, "jesse")
	b := mustCreate(t, s, "anna")
	keep, _ := s.NewSession(ctx, a.ID, "keep", false)
	other1, _ := s.NewSession(ctx, a.ID, "other1", true)
	other2, _ := s.NewSession(ctx, a.ID, "other2", false)
	foreign, _ := s.NewSession(ctx, b.ID, "anna", false)

	if err := s.RevokeOthers(ctx, a.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionAdmin(ctx, keep); err != nil {
		t.Fatalf("kept session: %v", err)
	}
	for _, tok := range []string{other1, other2} {
		if _, _, err := s.SessionAdmin(ctx, tok); !errors.Is(err, ErrNoSession) {
			t.Fatalf("other session: err = %v", err)
		}
	}
	if _, _, err := s.SessionAdmin(ctx, foreign); err != nil {
		t.Fatalf("other admin's session: %v", err)
	}
	list, err := s.Sessions(ctx, a.ID)
	if err != nil || len(list) != 1 || list[0].UserAgent != "keep" {
		t.Fatalf("sessions = %+v, %v", list, err)
	}
}

func TestRevokeSession(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	a := mustCreate(t, s, "jesse")
	b := mustCreate(t, s, "anna")
	tok, _ := s.NewSession(ctx, a.ID, "", false)
	_, sess, _ := s.SessionAdmin(ctx, tok)
	if err := s.RevokeSession(ctx, b.ID, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other admin's session: err = %v", err)
	}
	if err := s.RevokeSession(ctx, a.ID, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionAdmin(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("revoked: err = %v", err)
	}
}

// TestSessionAdminDoesNotWaitForWriter: a session check with a stale
// last_seen_at answers while the writer is busy; the touch lands afterwards.
func TestSessionAdminDoesNotWaitForWriter(t *testing.T) {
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
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := New(d, c.now)
	s.SetReader(rd)
	ctx := context.Background()
	a := mustCreate(t, s, "jesse")
	tok, _ := s.NewSession(ctx, a.ID, "", false)
	c.advance(2 * time.Minute)

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, _, err := s.SessionAdmin(ctx, tok); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		tx.Rollback()
		t.Fatal("session check waited for the writer to touch last_seen_at")
	}
	tx.Rollback()
	s.WaitTouches()
	var seen int64
	d.QueryRow(`SELECT last_seen_at FROM admin_sessions`).Scan(&seen)
	if seen != c.now().Unix() {
		t.Fatalf("last_seen_at = %d; want %d", seen, c.now().Unix())
	}
}
