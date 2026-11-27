package users

import (
	"context"
	"errors"
	"testing"
	"time"
)

const day = 24 * time.Hour

func sessionRows(t *testing.T, e *env) int {
	t.Helper()
	var n int
	if err := e.d.QueryRow(`SELECT COUNT(*) FROM user_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAppSessionLivesNinetyDaysFromLastUse(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	h := e.household(t, "A")
	u := e.newUser(t, "anna", h, 0, false)
	dev := e.device(t, h, u.ID, "browser")
	tok, err := e.s.NewSession(ctx, u.ID, dev, "app", AppSession)
	if err != nil {
		t.Fatal(err)
	}
	_, se, err := e.s.SessionUser(ctx, tok)
	if err != nil || !se.App {
		t.Fatalf("App = %v, err = %v: want an app session", se.App, err)
	}

	e.clk.advance(60 * day)
	if _, _, err := e.s.SessionUser(ctx, tok); err != nil {
		t.Fatalf("after 60 days: %v", err)
	}
	e.s.WaitTouches()
	e.clk.advance(60 * day)
	if _, _, err := e.s.SessionUser(ctx, tok); err != nil {
		t.Fatalf("60 days after the last use: %v", err)
	}
	e.s.WaitTouches()

	e.clk.advance(91 * day)
	if _, _, err := e.s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("91 days unused: got %v, want ErrNoSession", err)
	}
	if n := sessionRows(t, e); n != 0 {
		t.Fatalf("%d session rows left, want 0", n)
	}
}

func TestNewSessionDeletesExpiredAppSessions(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	h := e.household(t, "A")
	u := e.newUser(t, "anna", h, 0, false)
	dev := e.device(t, h, u.ID, "browser")
	if _, err := e.s.NewSession(ctx, u.ID, dev, "app", AppSession); err != nil {
		t.Fatal(err)
	}
	e.clk.advance(91 * day)
	if _, err := e.s.NewSession(ctx, u.ID, dev, "web", WebSession); err != nil {
		t.Fatal(err)
	}
	var apps int
	if err := e.d.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE app = 1`).Scan(&apps); err != nil {
		t.Fatal(err)
	}
	if apps != 0 || sessionRows(t, e) != 1 {
		t.Fatalf("app rows = %d, total = %d: want 0 and 1", apps, sessionRows(t, e))
	}
}
