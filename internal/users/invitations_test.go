package users

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestCreateViaInvitationWholeHousehold(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	u := e.newUser(t, "anna", hh, 0, true)
	if u.HouseholdID != hh || u.ProfileID != 0 || !u.CanManage {
		t.Fatalf("%+v", u)
	}
	if u.LastLoginAt != nil {
		t.Fatal("last login set")
	}
}

func TestCreateViaInvitationProfile(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	p := e.profile(t, hh, "kid")
	u := e.newUser(t, "anna", hh, p, false)
	if u.HouseholdID != hh || u.ProfileID != p || u.CanManage {
		t.Fatalf("%+v", u)
	}
	ctx := context.Background()
	if _, _, err := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh, ProfileID: p, CanManage: true}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("manage+profile: %v", err)
	}
	h2 := e.household(t, "Other")
	if _, _, err := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: h2, ProfileID: p}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("foreign profile: %v", err)
	}
	if _, _, err := e.s.CreateInvitation(ctx, NewInvitation{NewHouseholdName: "X", ProfileID: p}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("new household with profile: %v", err)
	}
	if _, _, err := e.s.CreateInvitation(ctx, NewInvitation{}); !errors.Is(err, ErrInvalidBinding) {
		t.Fatalf("neither: %v", err)
	}
}

func TestAcceptCreatesNewHouseholdWithLibraries(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	l1, l2, _ := e.library(t, "/a"), e.library(t, "/b"), e.library(t, "/c")
	inv, tok, err := e.s.CreateInvitation(ctx, NewInvitation{NewHouseholdName: "Family", LibraryIDs: []int64{l2, l1}, CanManage: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{l1, l2}
	if !reflect.DeepEqual(inv.LibraryIDs, want) {
		t.Fatalf("invitation libs %v", inv.LibraryIDs)
	}
	u, err := e.s.AcceptInvitation(ctx, tok, "anna", goodPW)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := e.d.QueryRow(`SELECT name FROM households WHERE id = ?`, u.HouseholdID).Scan(&name); err != nil || name != "Family" {
		t.Fatalf("name %q %v", name, err)
	}
	rows, _ := e.d.Query(`SELECT library_id FROM household_libraries WHERE household_id = ?`, u.HouseholdID)
	var got []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		got = append(got, id)
	}
	rows.Close()
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("household libs %v", got)
	}
	if !u.CanManage {
		t.Fatal("manage lost")
	}
}

func TestAcceptTwiceFails(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	_, tok, _ := e.s.CreateInvitation(context.Background(), NewInvitation{HouseholdID: hh})
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "anna", goodPW); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "bob", goodPW); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("got %v", err)
	}
	if _, err := e.s.InvitationByToken(context.Background(), tok); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("lookup: %v", err)
	}
}

func TestAcceptExpiredFails(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	_, tok, _ := e.s.CreateInvitation(context.Background(), NewInvitation{HouseholdID: hh})
	e.clk.advance(InviteTTL + time.Second)
	if _, err := e.s.AcceptInvitation(context.Background(), tok, "anna", goodPW); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("got %v", err)
	}
	if _, err := e.s.InvitationByToken(context.Background(), tok); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("lookup: %v", err)
	}
}

func TestAcceptRevokedFails(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	inv, tok, _ := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh})
	if err := e.s.RevokeInvitation(ctx, inv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AcceptInvitation(ctx, tok, "anna", goodPW); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("got %v", err)
	}
	if err := e.s.RevokeInvitation(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke unknown: %v", err)
	}
	if open, _ := e.s.OpenInvitations(ctx, 0); len(open) != 0 {
		t.Fatalf("open %v", open)
	}
}

func TestAcceptConcurrent(t *testing.T) {
	e := newEnv(t)
	hh := e.household(t, "H")
	_, tok, _ := e.s.CreateInvitation(context.Background(), NewInvitation{HouseholdID: hh})
	errs := make([]error, 2)
	users := make([]User, 2)
	var wg sync.WaitGroup
	for i, name := range []string{"anna", "bob"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			users[i], errs[i] = e.s.AcceptInvitation(context.Background(), tok, name, goodPW)
		}()
	}
	wg.Wait()
	ok, bad := 0, 0
	for i := range errs {
		switch {
		case errs[i] == nil && users[i].ID != 0:
			ok++
		case errors.Is(errs[i], ErrInvitationInvalid):
			bad++
		}
	}
	if ok != 1 || bad != 1 {
		t.Fatalf("errs %v", errs)
	}
	var n int
	e.d.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d users", n)
	}
}

func TestReissueKeepsExpiryAndKillsOldToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	inv, old, _ := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh, Label: "for anna"})
	e.clk.advance(time.Hour)
	fresh, err := e.s.ReissueInvitation(ctx, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.InvitationByToken(ctx, old); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("old: %v", err)
	}
	got, err := e.s.InvitationByToken(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ExpiresAt.Equal(inv.ExpiresAt) || got.Label != "for anna" || got.ID != inv.ID {
		t.Fatalf("%+v vs %+v", got, inv)
	}
	if _, err := e.s.ReissueInvitation(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestOpenInvitations(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h1, h2 := e.household(t, "A"), e.household(t, "B")
	e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: h1})
	e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: h2})
	e.s.CreateInvitation(ctx, NewInvitation{NewHouseholdName: "N"})
	if all, _ := e.s.OpenInvitations(ctx, 0); len(all) != 3 {
		t.Fatalf("all %d", len(all))
	}
	if one, _ := e.s.OpenInvitations(ctx, h1); len(one) != 1 || one[0].HouseholdID != h1 {
		t.Fatalf("one %+v", one)
	}
	e.clk.advance(InviteTTL + time.Second)
	if all, _ := e.s.OpenInvitations(ctx, 0); len(all) != 0 {
		t.Fatalf("expired still open: %d", len(all))
	}
}

func TestAcceptFailsWhenProfileMovedHousehold(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h1, h2 := e.household(t, "A"), e.household(t, "B")
	p := e.profile(t, h1, "kid")
	inv, tok, err := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: h1, ProfileID: p})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE profiles SET household_id = ? WHERE id = ?`, h2, p)
	if _, err := e.s.AcceptInvitation(ctx, tok, "anna", goodPW); !errors.Is(err, ErrInvitationInvalid) {
		t.Fatalf("got %v", err)
	}
	var used sql.NullInt64
	if err := e.d.QueryRow(`SELECT used_at FROM invitations WHERE id = ?`, inv.ID).Scan(&used); err != nil || used.Valid {
		t.Fatalf("invitation consumed: %v %v", used, err)
	}
	var n int
	e.d.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d users", n)
	}
}

func TestOpenLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hh := e.household(t, "H")
	_, tok, _ := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh})
	u, err := e.s.AcceptInvitation(ctx, tok, "anna", goodPW) // used: not open
	if err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.s.CreateInvitation(ctx, NewInvitation{HouseholdID: hh})
	e.s.RevokeInvitation(ctx, inv.ID) // revoked: not open
	e.s.CreateInvitation(ctx, NewInvitation{NewHouseholdName: "N"})
	link, _, err := e.s.CreatePasswordLink(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if i, p, err := e.s.OpenLinks(ctx); err != nil || i != 1 || p != 1 {
		t.Fatalf("open = %d invitations, %d password links (%v)", i, p, err)
	}
	if _, err := e.s.UsePasswordLink(ctx, link, "another-long-password"); err != nil {
		t.Fatal(err)
	}
	if _, p, _ := e.s.OpenLinks(ctx); p != 0 {
		t.Fatalf("a used password link counts: %d", p)
	}
	e.s.CreatePasswordLink(ctx, u.ID)
	e.clk.advance(max(InviteTTL, PasswordLinkTTL) + time.Second)
	if i, p, err := e.s.OpenLinks(ctx); err != nil || i != 0 || p != 0 {
		t.Fatalf("after expiry: %d invitations, %d password links (%v)", i, p, err)
	}
}
