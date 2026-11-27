package users

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// sessionOf starts a session for u and returns it.
func (e *env) sessionOf(t *testing.T, u User) Session {
	t.Helper()
	ctx := context.Background()
	tok, err := e.s.NewSession(ctx, u.ID, e.device(t, u.HouseholdID, u.ID, "browser"), "", WebSession)
	if err != nil {
		t.Fatal(err)
	}
	_, se, err := e.s.SessionUser(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	return se
}

func TestConfirmPasswordLockout(t *testing.T) {
	e := newEnv(t)
	u := e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	a, b := e.sessionOf(t, u), e.sessionOf(t, u)
	for i := 0; i < 10; i++ {
		se := a
		if i%2 == 1 {
			se = b
		}
		if err := e.s.ConfirmPassword(ctx, se, "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := e.s.ConfirmPassword(ctx, a, goodPW); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("got %v", err)
	}
	if !e.s.Locked("anna") {
		t.Fatal("not locked")
	}
	// Sign-ins from an address are a different source.
	if _, err := e.s.AuthenticateFrom(ctx, "1.2.3.4", "anna", goodPW); err != nil {
		t.Fatalf("sign-in: %v", err)
	}
}

func TestChangePasswordSharesLockout(t *testing.T) {
	e := newEnv(t)
	u := e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	se := e.sessionOf(t, u)
	for i := 0; i < 10; i++ {
		if err := e.s.ConfirmPassword(ctx, se, "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := e.s.ChangePassword(ctx, u.ID, goodPW, "another-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("got %v", err)
	}
	e.clk.advance(15 * time.Minute)
	if err := e.s.ChangePassword(ctx, u.ID, goodPW, "another-password"); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestSignInCapAcrossSources(t *testing.T) {
	e := newEnv(t)
	e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	for i := 1; i <= 50; i++ {
		if _, err := e.s.AuthenticateFrom(ctx, fmt.Sprint("s", i), "anna", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := e.s.AuthenticateFrom(ctx, "s51", "anna", goodPW); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("got %v", err)
	}
	if !e.s.Locked("anna") {
		t.Fatal("not locked")
	}
	e.clk.advance(15 * time.Minute)
	if _, err := e.s.AuthenticateFrom(ctx, "s51", "anna", goodPW); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestUnknownUsernameLocksLikeKnown(t *testing.T) {
	e := newEnv(t)
	e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	for _, name := range []string{"ghost", "anna"} {
		for i := 0; i < 10; i++ {
			if _, err := e.s.AuthenticateFrom(ctx, "s", name, "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("%s attempt %d: %v", name, i, err)
			}
		}
		if _, err := e.s.AuthenticateFrom(ctx, "s", name, goodPW); !errors.Is(err, ErrTooManyAttempts) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}
