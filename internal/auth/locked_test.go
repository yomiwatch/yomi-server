package auth

import (
	"errors"
	"testing"
)

func TestLockedDeviceCannotSelectOther(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	a, b := addProfile(t, d, "A"), addProfile(t, d, "B")
	if err := s.LockDevice(ctx, dev, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectProfile(ctx, dev, b, ""); !errors.Is(err, ErrProfileLocked) {
		t.Fatalf("other profile: err = %v, want ErrProfileLocked", err)
	}
	if _, err := s.SelectProfile(ctx, dev, a, ""); err != nil {
		t.Fatalf("locked profile: %v", err)
	}
	if err := s.LockDevice(ctx, dev, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectProfile(ctx, dev, b, ""); err != nil {
		t.Fatalf("after unlock: %v", err)
	}
}

func TestLockingRevokesOtherSessions(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	devTok, dev := pairDevice(t, s, "tv")
	a, b := addProfile(t, d, "A"), addProfile(t, d, "B")
	sessA, err := s.SelectProfile(ctx, dev, a, "")
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := s.SelectProfile(ctx, dev, b, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LockDevice(ctx, dev, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, sessB); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session of other profile: err = %v, want ErrInvalidToken", err)
	}
	if id, err := s.AuthenticateToken(ctx, sessA); err != nil || id.ProfileID != a {
		t.Fatalf("session of locked profile: %+v, %v", id, err)
	}
	if _, err := s.AuthenticateToken(ctx, devTok); err != nil {
		t.Fatalf("device token: %v", err)
	}
	// Even a session row that slips in (or survives) is not honoured.
	if _, err := d.Exec(`INSERT INTO session_tokens(token_hash, device_id, profile_id, created_at, last_seen)
		VALUES(?, ?, ?, ?, ?)`, hashToken("ys_x"), dev, b, s.now().Unix(), s.now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, "ys_x"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("stray session: err = %v, want ErrInvalidToken", err)
	}
}

func TestLockedProfileStillAsksPIN(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	a := addProfile(t, d, "A")
	if err := s.SetPIN(ctx, a, "1234"); err != nil {
		t.Fatal(err)
	}
	if err := s.LockDevice(ctx, dev, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectProfile(ctx, dev, a, ""); !errors.Is(err, ErrWrongPIN) {
		t.Fatalf("no PIN: err = %v, want ErrWrongPIN", err)
	}
	if _, err := s.SelectProfile(ctx, dev, a, "1234"); err != nil {
		t.Fatalf("right PIN: %v", err)
	}
}

func TestMoveLockedDeviceRefused(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	a := addProfile(t, d, "A")
	h2 := addHousehold(t, d, "Other")
	if err := s.LockDevice(ctx, dev, a); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveDevice(ctx, dev, h2); !errors.Is(err, ErrDeviceLocked) {
		t.Fatalf("err = %v, want ErrDeviceLocked", err)
	}
	if got := deviceHousehold(t, d, dev); got == h2 {
		t.Fatal("locked device was moved")
	}
}

func TestLockToProfileOfOtherHouseholdRefused(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	_, dev := pairDevice(t, s, "tv")
	h2 := addHousehold(t, d, "Other")
	foreign := addProfileIn(t, d, "F", h2)
	if err := s.LockDevice(ctx, dev, foreign); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("err = %v, want ErrUnknownProfile", err)
	}
	if err := s.LockDevice(ctx, 9999, 0); !errors.Is(err, ErrUnknownDevice) {
		t.Fatalf("unknown device: err = %v, want ErrUnknownDevice", err)
	}
	var locked *int64
	if err := d.QueryRow(`SELECT locked_profile_id FROM devices WHERE id = ?`, dev).Scan(&locked); err != nil || locked != nil {
		t.Fatalf("locked = %v, %v; want NULL", locked, err)
	}
}
