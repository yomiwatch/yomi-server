package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestMain(m *testing.M) {
	accounts.PasswordIterations = 1000
	os.Exit(m.Run())
}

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

type env struct {
	s   *Store
	d   *sql.DB
	clk *clock
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	return &env{s: New(d, c.now), d: d, clk: c}
}

func (e *env) exec(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	res, err := e.d.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (e *env) household(t *testing.T, name string) int64 {
	return e.exec(t, `INSERT INTO households(name, created_at) VALUES(?, 0)`, name)
}

func (e *env) profile(t *testing.T, household int64, name string) int64 {
	return e.exec(t, `INSERT INTO profiles(name, household_id) VALUES(?, ?)`, name, household)
}

func (e *env) library(t *testing.T, path string) int64 {
	return e.exec(t, `INSERT INTO libraries(kind, path) VALUES('movies', ?)`, path)
}

func (e *env) device(t *testing.T, household, userID int64, kind string) int64 {
	var uid any
	if userID != 0 {
		uid = userID
	}
	return e.exec(t, `INSERT INTO devices(name, token_hash, household_id, kind, user_id) VALUES('d', ?, ?, ?, ?)`,
		fmt.Sprint("dev-", deviceSeq.Add(1)), household, kind, uid)
}

var deviceSeq atomic.Int64

const goodPW = "correct-horse"

// newUser creates a user in household hh through an invitation.
func (e *env) newUser(t *testing.T, name string, hh, profile int64, manage bool) User {
	t.Helper()
	ctx := context.Background()
	_, tok, err := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh, ProfileID: profile, CanManage: manage})
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.s.AcceptInvitation(ctx, tok, name, goodPW)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPasswordTooShort(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	_, tok, err := e.s.CreateInvitation(context.Background(), NewInvitation{HouseholdID: hh})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "anna", strings.Repeat("a", 9)); !errors.Is(err, accounts.ErrPasswordTooShort) {
		t.Fatalf("9 chars: %v", err)
	}
	// A rejected password does not burn the invitation.
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "anna", strings.Repeat("a", 10)); err != nil {
		t.Fatalf("10 chars: %v", err)
	}
}

func TestUsernameTakenAmongUsers(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	e.newUser(t, "anna", hh, 0, false)
	_, tok, _ := e.s.CreateInvitation(context.Background(), NewInvitation{HouseholdID: hh})
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "Anna", goodPW); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("got %v", err)
	}
	// The token is not burned by a taken name.
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "bob", goodPW); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestSetBindingRejectsProfileOfOtherHousehold(t *testing.T) {
	e := newEnv(t)
	h1, h2 := e.household(t, "A"), e.household(t, "B")
	p2 := e.profile(t, h2, "p")
	u := e.newUser(t, "anna", h1, 0, false)
	err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: h1, ProfileID: p2})
	if !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("got %v", err)
	}
}

func TestSetBindingRejectsManageWithProfile(t *testing.T) {
	e := newEnv(t)
	h1 := e.household(t, "A")
	p := e.profile(t, h1, "p")
	u := e.newUser(t, "anna", h1, 0, false)
	err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: h1, ProfileID: p, CanManage: true})
	if !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("got %v", err)
	}
	if err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: 9999}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("missing household: %v", err)
	}
	if err := e.s.SetBinding(context.Background(), 9999, Binding{HouseholdID: h1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user: %v", err)
	}
}

// bindingFixture returns a user with a session and a browser device.
func bindingFixture(t *testing.T) (*env, User, string, int64) {
	e := newEnv(t)
	h1 := e.household(t, "A")
	u := e.newUser(t, "anna", h1, 0, false)
	dev := e.device(t, h1, u.ID, "browser")
	tok, err := e.s.NewSession(context.Background(), u.ID, dev, "ua", WebSession)
	if err != nil {
		t.Fatal(err)
	}
	return e, u, tok, dev
}

func assertEnded(t *testing.T, e *env, tok string, dev int64) {
	t.Helper()
	if _, _, err := e.s.SessionUser(context.Background(), tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("session still valid: %v", err)
	}
	var n int
	e.d.QueryRow(`SELECT COUNT(*) FROM devices WHERE id = ?`, dev).Scan(&n)
	if n != 0 {
		t.Fatal("browser device still exists")
	}
}

func TestHouseholdChangeEndsSessions(t *testing.T) {
	e, u, tok, dev := bindingFixture(t)
	h2 := e.household(t, "B")
	if err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: h2}); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
}

func TestProfileChangeEndsSessions(t *testing.T) {
	e, u, tok, dev := bindingFixture(t)
	p := e.profile(t, u.HouseholdID, "p")
	if err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: u.HouseholdID, ProfileID: p}); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
	got, _ := e.s.Get(context.Background(), u.ID)
	if got.ProfileID != p {
		t.Fatalf("profile = %d", got.ProfileID)
	}
}

func TestManageChangeEndsSessions(t *testing.T) {
	e, u, tok, dev := bindingFixture(t)
	if err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: u.HouseholdID, CanManage: true}); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
}

func TestSetBindingUnchangedKeepsSessions(t *testing.T) {
	e, u, tok, _ := bindingFixture(t)
	if err := e.s.SetBinding(context.Background(), u.ID, Binding{HouseholdID: u.HouseholdID}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.SessionUser(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
}

func TestAuthenticateLockout(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	e.newUser(t, "anna", hh, 0, false)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if _, err := e.s.AuthenticateFrom(ctx, "1.2.3.4", "anna", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := e.s.AuthenticateFrom(ctx, "1.2.3.4", "anna", goodPW); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("got %v", err)
	}
	if !e.s.Locked("Anna") {
		t.Fatal("not locked")
	}
}

func TestAuthenticate(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	e.newUser(t, "anna", hh, 0, false)
	ctx := context.Background()
	if _, err := e.s.AuthenticateFrom(ctx, "s", "nobody", goodPW); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown: %v", err)
	}
	e.clk.advance(time.Hour)
	u, err := e.s.AuthenticateFrom(ctx, "s", "ANNA", goodPW)
	if err != nil {
		t.Fatal(err)
	}
	if u.LastLoginAt == nil || !u.LastLoginAt.Equal(e.clk.now()) {
		t.Fatalf("last login = %v", u.LastLoginAt)
	}
}

func TestChangePassword(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	u := e.newUser(t, "anna", hh, 0, false)
	ctx := context.Background()
	if err := e.s.ChangePassword(ctx, u.ID, "wrong", "another-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("got %v", err)
	}
	if err := e.s.ChangePassword(ctx, u.ID, goodPW, "short"); !errors.Is(err, accounts.ErrPasswordTooShort) {
		t.Fatalf("got %v", err)
	}
	if err := e.s.ChangePassword(ctx, u.ID, goodPW, goodPW); !errors.Is(err, ErrPasswordUnchanged) {
		t.Fatalf("same password: %v", err)
	}
	if err := e.s.ChangePassword(ctx, u.ID, goodPW, "another-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AuthenticateFrom(ctx, "", "anna", "another-password"); err != nil {
		t.Fatal(err)
	}
}

func TestChangePasswordRefusesTemporaryPassword(t *testing.T) {
	e := newEnv(t)
	u := e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	tmp, err := e.s.ResetPassword(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.ChangePassword(ctx, u.ID, tmp, tmp); !errors.Is(err, ErrPasswordUnchanged) {
		t.Fatalf("got %v", err)
	}
	if got, _ := e.s.Get(ctx, u.ID); !got.MustChangePassword {
		t.Fatal("must-change was cleared")
	}
}

func TestSessionsLifecycle(t *testing.T) {
	e, u, tok, _ := bindingFixture(t)
	ctx := context.Background()
	if !strings.HasPrefix(tok, "yu_") {
		t.Fatalf("token %q", tok)
	}
	got, se, err := e.s.SessionUser(ctx, tok)
	if err != nil || got.ID != u.ID || se.UserID != u.ID || se.UserAgent != "ua" {
		t.Fatalf("%+v %+v %v", got, se, err)
	}
	e.clk.advance(IdleTTL + time.Second)
	if _, _, err := e.s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle: %v", err)
	}
	dev := e.device(t, u.HouseholdID, u.ID, "browser")
	keep, _ := e.s.NewSession(ctx, u.ID, dev, "", WebStaySignedIn)
	other, _ := e.s.NewSession(ctx, u.ID, dev, "", WebStaySignedIn)
	if err := e.s.RevokeOthers(ctx, u.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.SessionUser(ctx, other); !errors.Is(err, ErrNoSession) {
		t.Fatal("other survived")
	}
	e.clk.advance(StaySignedInTTL - time.Hour)
	if _, _, err := e.s.SessionUser(ctx, keep); err != nil {
		t.Fatalf("stay: %v", err)
	}
	if err := e.s.RevokeToken(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.SessionUser(ctx, keep); !errors.Is(err, ErrNoSession) {
		t.Fatal("revoked survived")
	}
}

func TestRevokeAllKeepsTVDevices(t *testing.T) {
	e, u, tok, dev := bindingFixture(t)
	tv := e.device(t, u.HouseholdID, 0, "tv")
	if err := e.s.RevokeAll(context.Background(), u.ID); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
	var n int
	e.d.QueryRow(`SELECT COUNT(*) FROM devices WHERE id = ?`, tv).Scan(&n)
	if n != 1 {
		t.Fatal("tv device deleted")
	}
}

func TestPasswordLinkSingleUseAndRevokesSessions(t *testing.T) {
	e, u, tok, dev := bindingFixture(t)
	ctx := context.Background()
	link, exp, err := e.s.CreatePasswordLink(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(e.clk.now().Add(PasswordLinkTTL)) {
		t.Fatalf("expires %v", exp)
	}
	if got, err := e.s.PasswordLinkUser(ctx, link); err != nil || got.ID != u.ID {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := e.s.UsePasswordLink(ctx, link, "short"); !errors.Is(err, accounts.ErrPasswordTooShort) {
		t.Fatalf("short: %v", err)
	}
	for i := 0; i < 10; i++ {
		e.s.AuthenticateFrom(ctx, "", "anna", "wrong-password")
	}
	if _, err := e.s.UsePasswordLink(ctx, link, "brand-new-password"); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
	if e.s.Locked("anna") {
		t.Fatal("lockout not reset")
	}
	if _, err := e.s.AuthenticateFrom(ctx, "", "anna", "brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.UsePasswordLink(ctx, link, "yet-another-password"); !errors.Is(err, ErrPasswordLinkInvalid) {
		t.Fatalf("reuse: %v", err)
	}
	if _, err := e.s.PasswordLinkUser(ctx, link); !errors.Is(err, ErrPasswordLinkInvalid) {
		t.Fatalf("lookup used: %v", err)
	}
}

func TestPasswordLinkExpires(t *testing.T) {
	e := newEnv(t)
	u := e.newUser(t, "anna", e.household(t, "H"), 0, false)
	link, _, _ := e.s.CreatePasswordLink(context.Background(), u.ID)
	e.clk.advance(PasswordLinkTTL + time.Second)
	if _, err := e.s.PasswordLinkUser(context.Background(), link); !errors.Is(err, ErrPasswordLinkInvalid) {
		t.Fatalf("got %v", err)
	}
}

func TestNewPasswordLinkReplacesOld(t *testing.T) {
	e := newEnv(t)
	u := e.newUser(t, "anna", e.household(t, "H"), 0, false)
	ctx := context.Background()
	old, _, _ := e.s.CreatePasswordLink(ctx, u.ID)
	cur, _, err := e.s.CreatePasswordLink(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.PasswordLinkUser(ctx, old); !errors.Is(err, ErrPasswordLinkInvalid) {
		t.Fatalf("old: %v", err)
	}
	if _, err := e.s.PasswordLinkUser(ctx, cur); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.CreatePasswordLink(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestListGetDelete(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h1, h2 := e.household(t, "A"), e.household(t, "B")
	e.newUser(t, "zed", h1, 0, false)
	e.newUser(t, "amy", h1, 0, false)
	b := e.newUser(t, "bob", h2, 0, false)
	all, _ := e.s.List(ctx, 0)
	if len(all) != 3 || all[0].Username != "amy" || all[1].Username != "zed" || all[2].Username != "bob" {
		t.Fatalf("%+v", all)
	}
	one, _ := e.s.List(ctx, h2)
	if len(one) != 1 {
		t.Fatalf("%+v", one)
	}
	dev := e.device(t, h2, b.ID, "browser")
	tok, _ := e.s.NewSession(ctx, b.ID, dev, "", WebSession)
	if err := e.s.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, e, tok, dev)
	if _, err := e.s.Get(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := e.s.Delete(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRevokeOthersRemovesTheirBrowserDevices(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := e.newUser(t, "anna", e.household(t, "Home"), 0, false)
	tv := e.device(t, u.HouseholdID, 0, "tv")
	d1, d2 := e.device(t, u.HouseholdID, u.ID, "browser"), e.device(t, u.HouseholdID, u.ID, "browser")
	keep, _ := e.s.NewSession(ctx, u.ID, d1, "", WebSession)
	e.s.NewSession(ctx, u.ID, d2, "", WebSession)
	if err := e.s.RevokeOthers(ctx, u.ID, keep); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	rows, err := e.d.Query(`SELECT id FROM devices WHERE id IN (?, ?, ?) ORDER BY id`, tv, d1, d2)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	if len(ids) != 2 || ids[0] != tv || ids[1] != d1 {
		t.Fatalf("devices left = %v, want the TV %d and the kept browser %d", ids, tv, d1)
	}
}

// A pending claim of a user whose household or profile changes is deleted,
// so it cannot land a TV in the household they left; used codes stay, and
// a manage-only change keeps the claim.
func TestBindingChangeDeletesPendingClaims(t *testing.T) {
	for _, c := range []struct {
		name string
		bind func(e *env, u User) Binding
		want int
	}{
		{"household", func(e *env, u User) Binding { return Binding{HouseholdID: e.household(t, "B")} }, 0},
		{"profile", func(e *env, u User) Binding {
			return Binding{HouseholdID: u.HouseholdID, ProfileID: e.profile(t, u.HouseholdID, "p")}
		}, 0},
		{"manage only", func(e *env, u User) Binding { return Binding{HouseholdID: u.HouseholdID, CanManage: true} }, 1},
	} {
		e, u, _, _ := bindingFixture(t)
		other := e.newUser(t, "bert", u.HouseholdID, 0, false)
		if _, err := e.d.Exec(`INSERT INTO pairing_codes(code, source, expires_at, approved, household_id, claimed_by_user_id, used)
			VALUES('AAAAAA','connect',9999999999,1,?,?,0), ('BBBBBB','connect',9999999999,1,?,?,1), ('CCCCCC','connect',9999999999,1,?,?,0)`,
			u.HouseholdID, u.ID, u.HouseholdID, u.ID, u.HouseholdID, other.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.s.SetBinding(context.Background(), u.ID, c.bind(e, u)); err != nil {
			t.Fatal(err)
		}
		var pending, used, others int
		e.d.QueryRow(`SELECT COUNT(*) FROM pairing_codes WHERE code = 'AAAAAA'`).Scan(&pending)
		e.d.QueryRow(`SELECT COUNT(*) FROM pairing_codes WHERE code = 'BBBBBB'`).Scan(&used)
		e.d.QueryRow(`SELECT COUNT(*) FROM pairing_codes WHERE code = 'CCCCCC'`).Scan(&others)
		if pending != c.want || used != 1 || others != 1 {
			t.Fatalf("%s: pending %d (want %d), used %d, others %d", c.name, pending, c.want, used, others)
		}
	}
}

func TestCreateFirstAdmin(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	u, err := e.s.CreateFirstAdmin(ctx, "Jesse", goodPW, hh, FirstProfile{})
	if err != nil {
		t.Fatal(err)
	}
	if !u.CanManage {
		t.Fatal("the first admin manages their household")
	}
	if !u.IsAdmin || u.MustChangePassword || u.Username != "jesse" || u.HouseholdID != hh || u.ProfileID != 0 {
		t.Fatalf("user = %+v", u)
	}
	if _, err := e.s.CreateFirstAdmin(ctx, "other", goodPW, hh, FirstProfile{}); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("second: %v", err)
	}
	if n, _ := e.s.CountAdmins(ctx); n != 1 {
		t.Fatalf("CountAdmins = %d", n)
	}
	if _, err := e.s.AuthenticateFrom(ctx, "1.2.3.4", "jesse", goodPW); err != nil {
		t.Fatal(err)
	}
}

// The first admin's profile is created with the admin, in their household.
func TestCreateFirstAdminProfile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	e.newUser(t, "anna", hh, 0, false)
	if _, err := e.s.CreateFirstAdmin(ctx, "anna", goodPW, hh, FirstProfile{Name: "Anna", Color: "amber"}); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("taken: %v", err)
	}
	if n := profileCount(t, e); n != 0 {
		t.Fatalf("profiles after a refused admin = %d", n)
	}
	if _, err := e.s.CreateFirstAdmin(ctx, "Jesse", goodPW, hh, FirstProfile{Name: "Jesse", Color: "amber"}); err != nil {
		t.Fatal(err)
	}
	var name, color string
	var household int64
	var pin, age any
	if err := e.d.QueryRow(`SELECT name, color, household_id, pin_hash, max_age FROM profiles`).Scan(&name, &color, &household, &pin, &age); err != nil {
		t.Fatal(err)
	}
	if name != "Jesse" || color != "amber" || household != hh || pin != nil || age != nil {
		t.Fatalf("profile = %q %q %d pin %v age %v", name, color, household, pin, age)
	}
	if _, err := e.s.CreateFirstAdmin(ctx, "other", goodPW, hh, FirstProfile{Name: "Other", Color: "amber"}); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("second: %v", err)
	}
	if n := profileCount(t, e); n != 1 {
		t.Fatalf("profiles = %d, want 1", n)
	}
}

func profileCount(t *testing.T, e *env) int {
	t.Helper()
	var n int
	if err := e.d.QueryRow(`SELECT COUNT(*) FROM profiles`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateFirstAdminValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	if _, err := e.s.CreateFirstAdmin(ctx, "jesse", "short", hh, FirstProfile{}); !errors.Is(err, accounts.ErrPasswordTooShort) {
		t.Fatalf("short: %v", err)
	}
	if _, err := e.s.CreateFirstAdmin(ctx, "j", goodPW, hh, FirstProfile{}); !errors.Is(err, accounts.ErrInvalidUsername) {
		t.Fatalf("name: %v", err)
	}
	e.newUser(t, "anna", hh, 0, false)
	if _, err := e.s.CreateFirstAdmin(ctx, "anna", goodPW, hh, FirstProfile{}); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("taken: %v", err)
	}
	if n, _ := e.s.CountAdmins(ctx); n != 0 {
		t.Fatalf("CountAdmins = %d", n)
	}
}

func TestCreateFirstAdminConcurrent(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	var wg sync.WaitGroup
	var ok, already atomic.Int64
	for i := range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.s.CreateFirstAdmin(context.Background(), fmt.Sprint("admin", i), goodPW, hh, FirstProfile{Name: fmt.Sprint("admin", i), Color: "amber"})
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrAlreadySetUp):
				already.Add(1)
			default:
				t.Errorf("err = %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || already.Load() != 4 {
		t.Fatalf("ok = %d, already = %d", ok.Load(), already.Load())
	}
	if n := profileCount(t, e); n != 1 {
		t.Fatalf("profiles = %d, want 1", n)
	}
}

func TestSetAdmin(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	first, err := e.s.CreateFirstAdmin(ctx, "root", goodPW, hh, FirstProfile{})
	if err != nil {
		t.Fatal(err)
	}
	anna := e.newUser(t, "anna", hh, 0, false)
	kid := e.newUser(t, "kid", hh, e.profile(t, hh, "Kid"), false)

	if err := e.s.SetAdmin(ctx, first.ID, 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := e.s.SetAdmin(ctx, first.ID, kid.ID, true); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("profile user: %v", err)
	}
	if err := e.s.SetAdmin(ctx, first.ID, first.ID, false); !errors.Is(err, ErrCannotChangeOwnAdmin) {
		t.Fatalf("self: %v", err)
	}
	if err := e.s.SetAdmin(ctx, first.ID, anna.ID, true); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.s.Get(ctx, anna.ID); !u.IsAdmin {
		t.Fatal("anna is not admin")
	}
	if n, _ := e.s.CountAdmins(ctx); n != 2 {
		t.Fatalf("CountAdmins = %d", n)
	}
	// anna revokes root: allowed, anna remains.
	if err := e.s.SetAdmin(ctx, anna.ID, first.ID, false); err != nil {
		t.Fatal(err)
	}
	// root (no longer admin) tries to revoke anna, the last one.
	if err := e.s.SetAdmin(ctx, first.ID, anna.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last: %v", err)
	}
	if u, _ := e.s.Get(ctx, anna.ID); !u.IsAdmin {
		t.Fatal("anna lost admin")
	}
}

func TestDeleteLastAdmin(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	root, _ := e.s.CreateFirstAdmin(ctx, "root", goodPW, hh, FirstProfile{})
	if err := e.s.Delete(ctx, root.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last: %v", err)
	}
	anna := e.newUser(t, "anna", hh, 0, false)
	if err := e.s.SetAdmin(ctx, root.ID, anna.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Delete(ctx, root.ID); err != nil {
		t.Fatalf("not last: %v", err)
	}
	if err := e.s.Delete(ctx, anna.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last again: %v", err)
	}
	if err := e.s.Delete(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestBindAdminToProfile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	root, _ := e.s.CreateFirstAdmin(ctx, "root", goodPW, hh, FirstProfile{})
	p := e.profile(t, hh, "Kid")
	if err := e.s.SetBinding(ctx, root.ID, Binding{HouseholdID: hh, ProfileID: p}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("admin to profile: %v", err)
	}
	// Other binding changes stay possible.
	if err := e.s.SetBinding(ctx, root.ID, Binding{HouseholdID: hh, CanManage: false}); err != nil {
		t.Fatal(err)
	}
	// The database refuses it too.
	if _, err := e.d.Exec(`UPDATE users SET profile_id = ? WHERE id = ?`, p, root.ID); err == nil {
		t.Fatal("trigger did not refuse an admin with a profile")
	}
	anna := e.newUser(t, "anna", hh, p, false)
	if _, err := e.d.Exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, anna.ID); err == nil {
		t.Fatal("trigger did not refuse making a profile user admin")
	}
}

func TestResetPassword(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	anna := e.newUser(t, "anna", hh, 0, false)
	dev := e.device(t, hh, anna.ID, "browser")
	if _, err := e.s.NewSession(ctx, anna.ID, dev, "ua", WebSession); err != nil {
		t.Fatal(err)
	}
	tok, _ := e.s.NewSession(ctx, anna.ID, 0, "ua", WebSession)
	for range lockoutMax {
		e.s.AuthenticateFrom(ctx, "9.9.9.9", "anna", "wrong-password")
	}
	if !e.s.Locked("anna") {
		t.Fatal("not locked")
	}
	tmp, err := e.s.ResetPassword(ctx, anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.s.Locked("anna") {
		t.Fatal("still locked")
	}
	if _, err := e.s.AuthenticateFrom(ctx, "1.1.1.1", "anna", goodPW); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: %v", err)
	}
	u, err := e.s.AuthenticateFrom(ctx, "1.1.1.1", "anna", tmp)
	if err != nil || !u.MustChangePassword {
		t.Fatalf("temporary: %+v, %v", u, err)
	}
	if _, _, err := e.s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("session survived: %v", err)
	}
	var n int
	e.d.QueryRow(`SELECT COUNT(*) FROM devices WHERE user_id = ? AND kind = 'browser'`, anna.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("%d browser devices left", n)
	}
	if err := e.s.ChangePassword(ctx, anna.ID, tmp, "brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.s.Get(ctx, anna.ID); u.MustChangePassword {
		t.Fatal("must_change_password not cleared")
	}
	if _, err := e.s.ResetPassword(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestResetPasswordByName(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	anna := e.newUser(t, "anna", hh, 0, false)
	u, tmp, err := e.s.ResetPasswordByName(ctx, " Anna ")
	if err != nil || u.ID != anna.ID || !u.MustChangePassword {
		t.Fatalf("%+v, %v", u, err)
	}
	if _, err := e.s.AuthenticateFrom(ctx, "x", "anna", tmp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.ResetPasswordByName(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, _, err := e.s.ResetPasswordByName(ctx, "!"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid: %v", err)
	}
}

func TestPasswordLinkClearsMustChangePassword(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	anna := e.newUser(t, "anna", hh, 0, false)
	if _, err := e.s.ResetPassword(ctx, anna.ID); err != nil {
		t.Fatal(err)
	}
	if u, err := e.s.Get(ctx, anna.ID); err != nil || !u.MustChangePassword {
		t.Fatalf("before the link: %+v, %v", u, err)
	}
	link, _, err := e.s.CreatePasswordLink(ctx, anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.s.UsePasswordLink(ctx, link, "brand-new-password")
	if err != nil || u.MustChangePassword {
		t.Fatalf("%+v, %v", u, err)
	}
}

func TestSetAdminOnUserBoundSinceRead(t *testing.T) {
	// SetAdmin reads the user through the reader. Point the reader at a
	// second database where the user is still unbound, as it was before a
	// concurrent SetBinding: the pre-check passes and the guarded UPDATE
	// matches nothing, which must not be reported as success.
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	root, _ := e.s.CreateFirstAdmin(ctx, "root", goodPW, hh, FirstProfile{})
	kid := e.newUser(t, "kid", hh, e.profile(t, hh, "Kid"), false)

	old, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Close() })
	var oldHH int64
	if err := old.QueryRow(`SELECT id FROM households LIMIT 1`).Scan(&oldHH); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO users(id, username, password_hash, household_id, created_at) VALUES(?, 'kid', 'x', ?, 0)`,
		kid.ID, oldHH); err != nil {
		t.Fatal(err)
	}
	e.s.SetReader(old)

	if err := e.s.SetAdmin(ctx, root.ID, kid.ID, true); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("err = %v", err)
	}
	var admin bool
	if err := e.d.QueryRow(`SELECT is_admin FROM users WHERE id = ?`, kid.ID).Scan(&admin); err != nil || admin {
		t.Fatalf("is_admin = %v, %v", admin, err)
	}
}
