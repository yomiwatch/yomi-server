package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/users"
)

type userResp struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	HouseholdID int64      `json:"householdId"`
	ProfileID   *int64     `json:"profileId"`
	CanManage   bool       `json:"canManage"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	Locked      bool       `json:"locked"`
	IsAdmin     bool       `json:"isAdmin"`
}

type invitationResp struct {
	ID               int64     `json:"id"`
	Label            string    `json:"label"`
	HouseholdID      *int64    `json:"householdId"`
	NewHouseholdName string    `json:"newHouseholdName"`
	LibraryIDs       []int64   `json:"libraryIds"`
	ProfileID        *int64    `json:"profileId"`
	CanManage        bool      `json:"canManage"`
	CreatedAt        time.Time `json:"createdAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	CreatedBy        string    `json:"createdBy"`
}

const testWebURL = "https://abc.yomi.direct:8098"

func withWebURL(c *Config) { c.WebURL = func() string { return testWebURL } }

// newUser creates a user through an invitation of the store.
func (e *env) newUser(name string, household, profile int64, manage bool) users.User {
	e.t.Helper()
	ctx := context.Background()
	_, tok, err := e.api.users.CreateInvitation(ctx, users.NewInvitation{HouseholdID: household, ProfileID: profile, CanManage: manage})
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.api.users.AcceptInvitation(ctx, tok, name, "a-long-password")
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// userSession gives u a browser device and a session and returns its token.
func (e *env) userSession(u users.User) string {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO devices(name, token_hash, household_id, kind, user_id) VALUES('b', ?, ?, 'browser', ?)`,
		"dev-"+u.Username, u.HouseholdID, u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	dev, _ := r.LastInsertId()
	tok, err := e.api.users.NewSession(context.Background(), u.ID, dev, "ua", users.WebSession)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// othersThanAdmin leaves the administrator of the setup (adminDo) out of
// a user list.
func othersThanAdmin(list []userResp) []userResp {
	var out []userResp
	for _, u := range list {
		if u.Username != "admin" {
			out = append(out, u)
		}
	}
	return out
}

func TestListUsers(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	p := e.profileIn("kid", hh)
	e.newUser("anna", hh, 0, true)
	e.newUser("bram", hh, p, false)
	w := e.adminDo("GET", "/users", nil)
	wantStatus(t, w, 200)
	got := othersThanAdmin(decodeBody[struct{ Users []userResp }](t, w).Users)
	if len(got) != 2 || got[0].Username != "anna" || !got[0].CanManage || got[0].ProfileID != nil || got[0].HouseholdID != hh {
		t.Fatalf("%+v", got)
	}
	if got[1].ProfileID == nil || *got[1].ProfileID != p || got[1].Locked || got[1].LastLoginAt != nil {
		t.Fatalf("%+v", got[1])
	}
}

func TestListUsersLocked(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	for i := 0; i < 10; i++ {
		e.api.users.AuthenticateFrom(context.Background(), "1.2.3.4", "anna", "wrong-password")
	}
	got := othersThanAdmin(decodeBody[struct{ Users []userResp }](t, e.adminDo("GET", "/users", nil)).Users)
	if len(got) != 1 || !got[0].Locked {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateUser(t *testing.T) {
	e := newEnv(t, withWebURL)
	h1, h2 := e.household("One"), e.household("Two")
	p := e.profileIn("kid", h2)
	u := e.newUser("anna", h1, 0, false)
	tok := e.userSession(u)
	w := e.adminDo("PUT", "/users/"+itoa(u.ID), map[string]any{"householdId": h2, "profileId": p, "canManage": false})
	wantStatus(t, w, 200)
	got := decodeBody[userResp](t, w)
	if got.HouseholdID != h2 || got.ProfileID == nil || *got.ProfileID != p {
		t.Fatalf("%+v", got)
	}
	if _, _, err := e.api.users.SessionUser(context.Background(), tok); err == nil {
		t.Fatal("session survived a household change")
	}
	w = e.adminDo("PUT", "/users/"+itoa(u.ID), map[string]any{"householdId": h1, "profileId": nil, "canManage": true})
	wantStatus(t, w, 200)
	if got := decodeBody[userResp](t, w); got.ProfileID != nil || !got.CanManage || got.HouseholdID != h1 {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateUserManageWithProfile400(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	p := e.profileIn("kid", hh)
	u := e.newUser("anna", hh, 0, false)
	w := e.adminDo("PUT", "/users/"+itoa(u.ID), map[string]any{"householdId": hh, "profileId": p, "canManage": true})
	wantStatus(t, w, 400)
	wantError(t, w, apierr.CodeInvalidBinding)
}

func TestUpdateUserErrors(t *testing.T) {
	e := newEnv(t, withWebURL)
	h1, h2 := e.household("One"), e.household("Two")
	p := e.profileIn("kid", h2)
	u := e.newUser("anna", h1, 0, false)
	path := "/users/" + itoa(u.ID)
	w := e.adminDo("PUT", path, map[string]any{"householdId": 9999, "canManage": false})
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeHouseholdNotFound)
	w = e.adminDo("PUT", path, map[string]any{"householdId": h1, "profileId": 9999})
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeProfileNotFound)
	w = e.adminDo("PUT", path, map[string]any{"householdId": h1, "profileId": p}) // profile of another household
	wantStatus(t, w, 400)
	wantError(t, w, apierr.CodeInvalidBinding)
	w = e.adminDo("PUT", "/users/9999", map[string]any{"householdId": h1})
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeNotFound)
}

func TestDeleteUser(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	wantStatus(t, e.adminDo("DELETE", "/users/"+itoa(u.ID), nil), 204)
	got := othersThanAdmin(decodeBody[struct{ Users []userResp }](t, e.adminDo("GET", "/users", nil)).Users)
	if len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	w := e.adminDo("DELETE", "/users/"+itoa(u.ID), nil)
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeNotFound)
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'user_removed'`).Scan(&n)
	if n != 1 {
		t.Fatalf("user_removed events = %d", n)
	}
}

func TestRevokeUserSessions(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	tok := e.userSession(u)
	wantStatus(t, e.adminDo("DELETE", "/users/"+itoa(u.ID)+"/sessions", nil), 204)
	if _, _, err := e.api.users.SessionUser(context.Background(), tok); err == nil {
		t.Fatal("session still valid")
	}
	wantStatus(t, e.adminDo("DELETE", "/users/9999/sessions", nil), 404)
}

func TestPasswordLinkURL(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	w := e.adminDo("POST", "/users/"+itoa(u.ID)+"/password-link", nil)
	wantStatus(t, w, 200)
	got := decodeBody[struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expiresAt"`
	}](t, w)
	tok, ok := strings.CutPrefix(got.URL, testWebURL+"/web/password/")
	if !ok || tok == "" {
		t.Fatalf("url = %q", got.URL)
	}
	if !got.ExpiresAt.Equal(e.clock.now().Add(users.PasswordLinkTTL)) {
		t.Fatalf("expiresAt = %v", got.ExpiresAt)
	}
	if lu, err := e.api.users.PasswordLinkUser(context.Background(), tok); err != nil || lu.ID != u.ID {
		t.Fatalf("token does not belong to the user: %v", err)
	}
	wantStatus(t, e.adminDo("POST", "/users/9999/password-link", nil), 404)
}

func TestPasswordLinkWithoutAddress409(t *testing.T) {
	e := newEnv(t)
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false)
	w := e.adminDo("POST", "/users/"+itoa(u.ID)+"/password-link", nil)
	wantStatus(t, w, 409)
	wantError(t, w, apierr.CodeAddressNotSet)
}

func TestCreateInvitationNewHousehold(t *testing.T) {
	e := newEnv(t, withWebURL)
	w := e.adminDo("POST", "/invitations", map[string]any{
		"label": "Grandma", "householdId": nil, "newHouseholdName": "Family", "libraryIds": []int64{e.lib}, "profileId": nil, "canManage": true})
	wantStatus(t, w, 201)
	got := decodeBody[struct {
		Invitation invitationResp `json:"invitation"`
		URL        string         `json:"url"`
	}](t, w)
	inv := got.Invitation
	if inv.Label != "Grandma" || inv.HouseholdID != nil || inv.NewHouseholdName != "Family" || len(inv.LibraryIDs) != 1 || !inv.CanManage || inv.CreatedBy != "admin" {
		t.Fatalf("%+v", inv)
	}
	tok, ok := strings.CutPrefix(got.URL, testWebURL+"/web/invite/")
	if !ok || tok == "" {
		t.Fatalf("url = %q", got.URL)
	}
	if _, err := e.api.users.InvitationByToken(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	list := decodeBody[struct{ Invitations []invitationResp }](t, e.adminDo("GET", "/invitations", nil)).Invitations
	if len(list) != 1 || list[0].ID != inv.ID || list[0].CreatedBy != "admin" {
		t.Fatalf("%+v", list)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'invitation_created'`).Scan(&n)
	if n != 1 {
		t.Fatalf("invitation_created events = %d", n)
	}
}

func TestCreateInvitationExistingHousehold(t *testing.T) {
	e := newEnv(t, withWebURL)
	hh := e.household("Home")
	p := e.profileIn("kid", hh)
	w := e.adminDo("POST", "/invitations", map[string]any{"label": "Kid", "householdId": hh, "profileId": p})
	wantStatus(t, w, 201)
	inv := decodeBody[struct{ Invitation invitationResp }](t, w).Invitation
	if inv.HouseholdID == nil || *inv.HouseholdID != hh || inv.ProfileID == nil || *inv.ProfileID != p {
		t.Fatalf("%+v", inv)
	}
	w = e.adminDo("POST", "/invitations", map[string]any{"householdId": hh, "profileId": p, "canManage": true})
	wantStatus(t, w, 400)
	wantError(t, w, apierr.CodeInvalidBinding)
	w = e.adminDo("POST", "/invitations", map[string]any{"householdId": nil, "newHouseholdName": "  "})
	wantStatus(t, w, 400)
	wantError(t, w, apierr.CodeInvalidBinding)
	w = e.adminDo("POST", "/invitations", map[string]any{"householdId": 9999})
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeHouseholdNotFound)
	w = e.adminDo("POST", "/invitations", map[string]any{"newHouseholdName": "X", "libraryIds": []int64{9999}})
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeLibraryNotFound)
}

func TestCreateInvitationWithoutAddress409(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/invitations", map[string]any{"label": "x", "newHouseholdName": "Family"})
	wantStatus(t, w, 409)
	wantError(t, w, apierr.CodeAddressNotSet)
	if open, _ := e.api.users.OpenInvitations(context.Background(), 0); len(open) != 0 {
		t.Fatalf("an invitation was stored without an address: %+v", open)
	}
}

func TestReissueReturnsNewURL(t *testing.T) {
	e := newEnv(t, withWebURL)
	w := e.adminDo("POST", "/invitations", map[string]any{"label": "Grandma", "newHouseholdName": "Family"})
	wantStatus(t, w, 201)
	created := decodeBody[struct {
		Invitation invitationResp `json:"invitation"`
		URL        string         `json:"url"`
	}](t, w)
	w = e.adminDo("POST", "/invitations/"+itoa(created.Invitation.ID)+"/reissue", nil)
	wantStatus(t, w, 200)
	url := decodeBody[map[string]string](t, w)["url"]
	if !strings.HasPrefix(url, testWebURL+"/web/invite/") || url == created.URL {
		t.Fatalf("url = %q (old %q)", url, created.URL)
	}
	oldTok := strings.TrimPrefix(created.URL, testWebURL+"/web/invite/")
	if _, err := e.api.users.InvitationByToken(context.Background(), oldTok); err == nil {
		t.Fatal("the old link still works")
	}
	w = e.adminDo("POST", "/invitations/9999/reissue", nil)
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeInvitationNotFound)
}

func TestReissueWithoutAddress409(t *testing.T) {
	e := newEnv(t)
	inv, _, err := e.api.users.CreateInvitation(context.Background(), users.NewInvitation{NewHouseholdName: "F"})
	if err != nil {
		t.Fatal(err)
	}
	w := e.adminDo("POST", "/invitations/"+itoa(inv.ID)+"/reissue", nil)
	wantStatus(t, w, 409)
	wantError(t, w, apierr.CodeAddressNotSet)
}

func TestRevokeInvitation(t *testing.T) {
	e := newEnv(t, withWebURL)
	w := e.adminDo("POST", "/invitations", map[string]any{"newHouseholdName": "Family"})
	id := decodeBody[struct{ Invitation invitationResp }](t, w).Invitation.ID
	wantStatus(t, e.adminDo("DELETE", "/invitations/"+itoa(id), nil), 204)
	if list := decodeBody[struct{ Invitations []invitationResp }](t, e.adminDo("GET", "/invitations", nil)).Invitations; len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	w = e.adminDo("DELETE", "/invitations/"+itoa(id), nil)
	wantStatus(t, w, 404)
	wantError(t, w, apierr.CodeInvitationNotFound)
}

func TestUserAddedEventOnAccept(t *testing.T) {
	// The accept route is part 2; the event helper is what it will call.
	e := newEnv(t, withWebURL)
	e.api.userAdded(context.Background(), users.User{Username: "anna", HouseholdID: e.household("Home")})
	var data string
	if err := e.db.QueryRow(`SELECT data_json FROM events WHERE kind = 'user_added'`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, `"username":"anna"`) || !strings.Contains(data, `"household":"Home"`) {
		t.Fatalf("data = %s", data)
	}
}

func TestUserCookieRejectedOnAdminAPI(t *testing.T) {
	e := newEnv(t, withWebURL)
	for _, path := range []string{"/users", "/invitations"} {
		for _, name := range []string{auth.SecureUserCookie, auth.PlainUserCookie} {
			w := e.do(e.h, "GET", "/admin/api/v1"+path, nil, withCookie(&http.Cookie{Name: name, Value: "whatever"}))
			wantStatus(t, w, 401)
			wantError(t, w, apierr.CodeAdminUnauthorized)
		}
	}
}
