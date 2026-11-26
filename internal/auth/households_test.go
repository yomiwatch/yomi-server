package auth

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func addHousehold(t *testing.T, d *sql.DB, name string) int64 {
	t.Helper()
	r, err := d.Exec(`INSERT INTO households(name, created_at) VALUES(?, 0)`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func addProfileIn(t *testing.T, d *sql.DB, name string, household int64) int64 {
	t.Helper()
	r, err := d.Exec(`INSERT INTO profiles(name, household_id) VALUES(?, ?)`, name, household)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func deviceHousehold(t *testing.T, d *sql.DB, deviceID int64) int64 {
	t.Helper()
	var h int64
	if err := d.QueryRow(`SELECT household_id FROM devices WHERE id = ?`, deviceID).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSelectProfileOtherHouseholdIsUnknown(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	other := addHousehold(t, d, "Grandparents")
	_, dev := pairDevice(t, s, "Living room") // household 1
	foreign := addProfileIn(t, d, "Grandpa", other)
	if _, err := s.SelectProfile(ctx, dev, foreign, ""); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("select profile of another household: err = %v, want ErrUnknownProfile", err)
	}
	own := addProfileIn(t, d, "Anna", 1)
	if _, err := s.SelectProfile(ctx, dev, own, ""); err != nil {
		t.Fatalf("select own profile: %v", err)
	}
}

func TestMoveDeviceRevokesForeignSessions(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	b := addHousehold(t, d, "Grandparents")
	_, dev := pairDevice(t, s, "Living room")
	inA := addProfileIn(t, d, "Anna", 1)
	inB := addProfileIn(t, d, "Grandpa", b)
	tokA, err := s.SelectProfile(ctx, dev, inA, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveDevice(ctx, dev, b); err != nil {
		t.Fatal(err)
	}
	if got := deviceHousehold(t, d, dev); got != b {
		t.Fatalf("device household = %d, want %d", got, b)
	}
	if _, err := s.AuthenticateToken(ctx, tokA); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session of a profile of the old household: err = %v, want ErrInvalidToken", err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM session_tokens WHERE profile_id = ?`, inA).Scan(&n)
	if n != 0 {
		t.Fatalf("%d session tokens of the old household left", n)
	}
	tokB, err := s.SelectProfile(ctx, dev, inB, "")
	if err != nil {
		t.Fatalf("select profile of the new household: %v", err)
	}
	// Moving again within the same household keeps the session.
	if err := s.MoveDevice(ctx, dev, b); err != nil {
		t.Fatal(err)
	}
	if id, err := s.AuthenticateToken(ctx, tokB); err != nil || id.ProfileID != inB {
		t.Fatalf("session of the new household: %+v, %v", id, err)
	}
	if _, err := s.SelectProfile(ctx, dev, inA, ""); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("select old household's profile after move: err = %v", err)
	}
	if err := s.MoveDevice(ctx, 999, b); !errors.Is(err, ErrUnknownDevice) {
		t.Fatalf("move unknown device: err = %v, want ErrUnknownDevice", err)
	}
}

// A session whose profile and device are in different households never
// authenticates, even if a token slipped through (defence in depth).
func TestMismatchedHouseholdSessionRejected(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	b := addHousehold(t, d, "Grandparents")
	_, dev := pairDevice(t, s, "Living room")
	p := addProfileIn(t, d, "Anna", 1)
	tok, err := s.SelectProfile(ctx, dev, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE devices SET household_id = ? WHERE id = ?`, b, dev); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("mismatched session: err = %v, want ErrInvalidToken", err)
	}
}

func TestMoveProfileRevokesForeignSessions(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	b := addHousehold(t, d, "Grandparents")
	_, devA := pairDevice(t, s, "Living room")
	_, devB := pairDevice(t, s, "Grandparents TV")
	if err := s.MoveDevice(ctx, devB, b); err != nil {
		t.Fatal(err)
	}
	p := addProfileIn(t, d, "Anna", 1)
	tokA, err := s.SelectProfile(ctx, devA, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveProfile(ctx, p, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateToken(ctx, tokA); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session on a device outside the new household: err = %v", err)
	}
	if _, err := s.SelectProfile(ctx, devB, p, ""); err != nil {
		t.Fatalf("select moved profile on a device of its new household: %v", err)
	}
	if err := s.MoveProfile(ctx, 999, b); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("move unknown profile: err = %v", err)
	}
}

func TestClaimStoresHousehold(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	h2 := addHousehold(t, d, "Grandparents")

	code, _, err := s.RequestLocalCode(ctx, "Bedroom", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: h2}); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, code, "", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.AuthenticateToken(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got := deviceHousehold(t, d, id.DeviceID); got != h2 {
		t.Fatalf("local: device household = %d, want %d", got, h2)
	}

	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), PairingTarget{HouseholdID: h2}, ""); err != nil {
		t.Fatal(err)
	}
	tok, err = s.Exchange(ctx, "K7P4QX", "Kitchen", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err = s.AuthenticateToken(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got := deviceHousehold(t, d, id.DeviceID); got != h2 {
		t.Fatalf("connect: device household = %d, want %d", got, h2)
	}
}

// A code without a household (from before households) pairs into the
// household with the lowest id.
func TestExchangeWithoutHouseholdUsesLowest(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	addHousehold(t, d, "Grandparents")
	if _, err := d.Exec(`INSERT INTO pairing_codes(code, source, expires_at, approved) VALUES('K7P4QX', 'connect', ?, 1)`,
		c.now().Add(5*time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, "K7P4QX", "Kitchen", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := s.AuthenticateToken(ctx, tok)
	if got := deviceHousehold(t, d, id.DeviceID); got != 1 {
		t.Fatalf("device household = %d, want 1", got)
	}
}

// A pairing target with a profile and a user locks the TV to the profile
// and records who paired it, for local and Connect codes alike.
func TestPairingTargetLockAndUser(t *testing.T) {
	s, d, c := newTest(t)
	ctx := t.Context()
	h2 := addHousehold(t, d, "Grandparents")
	p, _ := d.Exec(`INSERT INTO profiles(name, household_id) VALUES('Grandma', ?)`, h2)
	profile, _ := p.LastInsertId()
	u, err := d.Exec(`INSERT INTO users(username, password_hash, household_id, created_at) VALUES('anna', 'x', ?, 0)`, h2)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := u.LastInsertId()
	target := PairingTarget{HouseholdID: h2, ProfileID: profile, UserID: user}
	check := func(tok string) {
		t.Helper()
		id, err := s.AuthenticateToken(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		var locked, by sql.NullInt64
		d.QueryRow(`SELECT locked_profile_id, paired_by_user_id FROM devices WHERE id = ?`, id.DeviceID).Scan(&locked, &by)
		if locked.Int64 != profile || by.Int64 != user {
			t.Fatalf("device locked to %v, paired by %v; want %d, %d", locked, by, profile, user)
		}
	}

	code, _, _ := s.RequestLocalCode(ctx, "Bedroom", "")
	if err := s.Approve(ctx, code, target); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, code, "", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	check(tok)
	if err := s.RecordConnectClaim(ctx, "K7P4QX", c.now().Add(5*time.Minute), target, ""); err != nil {
		t.Fatal(err)
	}
	tok, err = s.Exchange(ctx, "K7P4QX", "Kitchen", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	check(tok)

	// An administrator's pairing without a lock leaves both empty.
	_, dev := pairDevice(t, s, "tv")
	var locked, by sql.NullInt64
	d.QueryRow(`SELECT locked_profile_id, paired_by_user_id FROM devices WHERE id = ?`, dev).Scan(&locked, &by)
	if locked.Valid || by.Valid {
		t.Fatalf("admin pairing: locked %v, paired by %v; want both NULL", locked, by)
	}
}

// A code whose lock profile moved to another household is refused.
func TestPairingLockProfileMovedRefused(t *testing.T) {
	s, d, _ := newTest(t)
	ctx := t.Context()
	h2 := addHousehold(t, d, "Grandparents")
	p := addProfile(t, d, "A") // household 1
	code, _, _ := s.RequestLocalCode(ctx, "Bedroom", "")
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1, ProfileID: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE profiles SET household_id = ? WHERE id = ?`, h2, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, code, "", "10.0.0.1", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("exchange = %v, want ErrInvalidCode", err)
	}
}
