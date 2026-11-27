package httpapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/users"
)

// hhFixture: households A and B; in A the manager mia, a second manager
// max, the household user uma and the profile user pia (of profile pa);
// in B the user xan and the profile pb.
type hhFixture struct {
	e                       *env
	a, b                    int64
	pa, pb                  int64
	mia, max, uma, pia, xan users.User
	cm                      *http.Cookie // mia's, password confirmed
}

func newHouseholdFixture(t *testing.T, opts ...func(*Config)) *hhFixture {
	t.Helper()
	e := newEnv(t, opts...)
	f := &hhFixture{e: e, a: e.household("A"), b: e.household("B")}
	f.pa, f.pb = e.profileIn("Kid", f.a), e.profileIn("Other kid", f.b)
	f.mia = e.newUser("mia", f.a, 0, true)
	f.max = e.newUser("max", f.a, 0, true)
	f.uma = e.newUser("uma", f.a, 0, false)
	f.pia = e.newUser("pia", f.a, f.pa, false)
	f.xan = e.newUser("xan", f.b, 0, false)
	f.cm = e.confirmedCookie("mia")
	return f
}

// do makes a web request as mia.
func (f *hhFixture) do(method, path string, body any) *httptest.ResponseRecorder {
	f.e.t.Helper()
	return f.e.webDo(method, "/household"+path, body, withCookie(f.cm))
}

type webHouseholdResp struct {
	Household struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"household"`
	Ages         []int `json:"ages"`
	RatingSystem struct {
		Country string `json:"country"`
		Name    string `json:"name"`
	} `json:"ratingSystem"`
	Profiles []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Color  string `json:"color"`
		HasPin bool   `json:"hasPin"`
		MaxAge *int   `json:"maxAge"`
	} `json:"profiles"`
	Users       []webHouseholdUserResp `json:"users"`
	Invitations []struct {
		ID        int64     `json:"id"`
		Label     string    `json:"label"`
		ProfileID *int64    `json:"profileId"`
		CreatedBy *string   `json:"createdBy"`
		ExpiresAt time.Time `json:"expiresAt"`
	} `json:"invitations"`
}

type webHouseholdUserResp struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	ProfileID   *int64     `json:"profileId"`
	CanManage   bool       `json:"canManage"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	Locked      bool       `json:"locked"`
	Self        bool       `json:"self"`
}

// adminInvite makes an invitation for household through the admin API.
func (e *env) adminInvite(label string, household int64) int64 {
	e.t.Helper()
	w := e.adminDo("POST", "/invitations", map[string]any{"label": label, "householdId": household})
	wantStatus(e.t, w, http.StatusCreated)
	return decodeBody[struct {
		Invitation invitationResp `json:"invitation"`
	}](e.t, w).Invitation.ID
}

func TestHouseholdNonManager403(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	c := f.e.webCookie("uma")
	p, u, inv := itoa(f.pa), itoa(f.pia.ID), itoa(f.e.adminInvite("Gast", f.a))
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", "", nil},
		{"POST", "/profiles", map[string]any{"name": "New"}},
		{"PUT", "/profiles/" + p, map[string]any{"name": "New"}},
		{"DELETE", "/profiles/" + p, nil},
		{"GET", "/profiles/" + p + "/dependents", nil},
		{"PUT", "/profiles/" + p + "/pin", map[string]any{"pin": "1234"}},
		{"DELETE", "/profiles/" + p + "/pin", nil},
		{"PUT", "/users/" + u, map[string]any{"profileId": nil}},
		{"DELETE", "/users/" + u, nil},
		{"POST", "/users/" + u + "/password-link", map[string]any{}},
		{"DELETE", "/users/" + u + "/sessions", nil},
		{"POST", "/invitations", map[string]any{"label": "x"}},
		{"POST", "/invitations/" + inv + "/reissue", map[string]any{}},
		{"DELETE", "/invitations/" + inv, nil},
	}
	for _, r := range routes {
		w := f.e.webDo(r.method, "/household"+r.path, r.body, withCookie(c))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: status %d, want 403 (%s)", r.method, r.path, w.Code, w.Body)
			continue
		}
		wantError(t, w, "not_household_manager")
	}
	if n := len(f.e.eventsOf("user_removed")); n != 0 {
		t.Fatalf("user_removed events = %d", n)
	}
}

func TestHouseholdAgesFollowRatingCountry(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	f.e.db.Exec(`INSERT OR REPLACE INTO settings(key, value) VALUES('rating_country', 'NL')`)
	got := decodeBody[webHouseholdResp](t, f.do("GET", "", nil))
	if !slices.Equal(got.Ages, []int{6, 9, 12, 14, 16}) || got.RatingSystem.Country != "NL" || got.RatingSystem.Name != "Kijkwijzer" {
		t.Fatalf("ages %v, system %+v", got.Ages, got.RatingSystem)
	}
}

func TestHouseholdListOwnOnly(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	f.e.adminInvite("For B", f.b)
	ownInv := f.e.adminInvite("For A", f.a)
	w := f.do("GET", "", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[webHouseholdResp](t, w)
	if got.Household.ID != f.a || got.Household.Name != "A" || len(got.Ages) == 0 {
		t.Fatalf("household = %+v, ages %v", got.Household, got.Ages)
	}
	if len(got.Profiles) != 1 || got.Profiles[0].ID != f.pa || got.Profiles[0].Name != "Kid" {
		t.Fatalf("profiles = %+v", got.Profiles)
	}
	names := map[string]webHouseholdUserResp{}
	for _, u := range got.Users {
		names[u.Username] = u
	}
	if len(got.Users) != 4 || names["xan"].ID != 0 {
		t.Fatalf("users = %+v", got.Users)
	}
	if !names["mia"].Self || names["max"].Self || !names["max"].CanManage || names["uma"].CanManage ||
		names["pia"].ProfileID == nil || *names["pia"].ProfileID != f.pa || names["uma"].ProfileID != nil ||
		names["mia"].LastLoginAt == nil {
		t.Fatalf("users = %+v", got.Users)
	}
	if len(got.Invitations) != 1 || got.Invitations[0].ID != ownInv || got.Invitations[0].Label != "For A" ||
		got.Invitations[0].CreatedBy == nil || got.Invitations[0].ExpiresAt.IsZero() {
		t.Fatalf("invitations = %+v", got.Invitations)
	}
}

func (e *env) profileHousehold(id int64) int64 {
	e.t.Helper()
	var hh int64
	if err := e.db.QueryRow(`SELECT household_id FROM profiles WHERE id = ?`, id).Scan(&hh); err != nil {
		e.t.Fatal(err)
	}
	return hh
}

func TestCreateProfileIgnoresHouseholdID(t *testing.T) {
	f := newHouseholdFixture(t)
	w := f.do("POST", "/profiles", map[string]any{"name": " New ", "householdId": f.b, "color": "blue", "pin": "1234", "maxAge": 12})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[map[string]any](t, w)
	if p["name"] != "New" || p["color"] != "blue" || p["hasPin"] != true || p["maxAge"] != float64(12) {
		t.Fatalf("profile = %v", p)
	}
	if _, ok := p["householdId"]; ok {
		t.Fatalf("profile = %v, want no householdId", p)
	}
	if hh := f.e.profileHousehold(int64(p["id"].(float64))); hh != f.a {
		t.Fatalf("household = %d, want %d", hh, f.a)
	}
	wantError(t, f.do("POST", "/profiles", map[string]any{}), "profile_name_required")
	wantError(t, f.do("POST", "/profiles", map[string]any{"name": "x", "pin": "12"}), "invalid_pin")
}

func TestEditProfileOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t)
	pb := itoa(f.pb)
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/profiles/" + pb, map[string]any{"name": "Mine now"}},
		{"DELETE", "/profiles/" + pb, nil},
		{"GET", "/profiles/" + pb + "/dependents", nil},
	} {
		w := f.do(r.method, r.path, r.body)
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "profile_not_found")
	}
	var name string
	if err := f.e.db.QueryRow(`SELECT name FROM profiles WHERE id = ?`, f.pb).Scan(&name); err != nil || name != "Other kid" {
		t.Fatalf("name = %q, %v", name, err)
	}
	// The own profile can be edited; a householdId in the body is ignored.
	wantStatus(t, f.do("PUT", "/profiles/"+itoa(f.pa), map[string]any{"name": "Kiddo", "householdId": f.b, "maxAge": nil}),
		http.StatusNoContent)
	if hh := f.e.profileHousehold(f.pa); hh != f.a {
		t.Fatalf("household = %d, want %d", hh, f.a)
	}
}

func TestSetPinOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t)
	for _, method := range []string{"PUT", "DELETE"} {
		w := f.do(method, "/profiles/"+itoa(f.pb)+"/pin", map[string]any{"pin": "1234"})
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "profile_not_found")
	}
	var has bool
	if err := f.e.db.QueryRow(`SELECT pin_hash IS NOT NULL FROM profiles WHERE id = ?`, f.pb).Scan(&has); err != nil || has {
		t.Fatalf("pin set = %v, %v", has, err)
	}
	wantStatus(t, f.do("PUT", "/profiles/"+itoa(f.pa)+"/pin", map[string]any{"pin": "1234"}), http.StatusNoContent)
	wantError(t, f.do("PUT", "/profiles/"+itoa(f.pa)+"/pin", map[string]any{"pin": "12"}), "invalid_pin")
	wantStatus(t, f.do("DELETE", "/profiles/"+itoa(f.pa)+"/pin", nil), http.StatusNoContent)
}

func TestDeleteProfileRemovesProfileUsersAndLockedTVs(t *testing.T) {
	f := newHouseholdFixture(t)
	tv := f.e.tvIn("Kitchen", f.a)
	wantStatus(t, f.e.lock(tv, f.pa), http.StatusOK)
	w := f.do("GET", "/profiles/"+itoa(f.pa)+"/dependents", nil)
	wantStatus(t, w, http.StatusOK)
	dep := decodeBody[struct {
		Users []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"users"`
		Devices []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"devices"`
	}](t, w)
	if len(dep.Users) != 1 || dep.Users[0].ID != f.pia.ID || len(dep.Devices) != 1 || dep.Devices[0].ID != tv {
		t.Fatalf("dependents = %+v", dep)
	}
	wantStatus(t, f.do("DELETE", "/profiles/"+itoa(f.pa), nil), http.StatusNoContent)
	if _, err := f.e.api.users.Get(t.Context(), f.pia.ID); err == nil {
		t.Fatal("the profile's user survived")
	}
	for _, d := range f.e.devices() {
		if d.ID == tv {
			t.Fatal("the locked TV survived")
		}
	}
	if ev := f.e.eventsOf("device_removed"); len(ev) != 1 || ev[0].Data["name"] != "Kitchen" || ev[0].Data["byUser"] != "mia" {
		t.Fatalf("device_removed events = %+v", ev)
	}
	wantError(t, f.do("DELETE", "/profiles/"+itoa(f.pa), nil), "profile_not_found")
}

func TestInvalidMaxAge400(t *testing.T) {
	f := newHouseholdFixture(t)
	for _, w := range []*httptest.ResponseRecorder{
		f.do("POST", "/profiles", map[string]any{"name": "New", "maxAge": 5}),
		f.do("PUT", "/profiles/"+itoa(f.pa), map[string]any{"maxAge": 18}),
	} {
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_max_age")
	}
}

func TestEditUserToProfile(t *testing.T) {
	f := newHouseholdFixture(t)
	c := f.e.webCookie("uma")
	w := f.do("PUT", "/users/"+itoa(f.uma.ID), map[string]any{"profileId": f.pa})
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[webHouseholdUserResp](t, w)
	if got.ID != f.uma.ID || got.ProfileID == nil || *got.ProfileID != f.pa || got.CanManage || got.Self {
		t.Fatalf("user = %+v", got)
	}
	// A changed binding ends the user's sessions.
	wantStatus(t, f.e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
	// And back to the whole household.
	w = f.do("PUT", "/users/"+itoa(f.uma.ID), map[string]any{"profileId": nil})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[webHouseholdUserResp](t, w); got.ProfileID != nil {
		t.Fatalf("user = %+v", got)
	}
}

func TestEditUserProfileOfOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t)
	w := f.do("PUT", "/users/"+itoa(f.uma.ID), map[string]any{"profileId": f.pb})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
	if u, _ := f.e.api.users.Get(t.Context(), f.uma.ID); u.ProfileID != 0 || u.HouseholdID != f.a {
		t.Fatalf("user = %+v", u)
	}
}

func TestEditUserIgnoresCanManage(t *testing.T) {
	f := newHouseholdFixture(t)
	w := f.do("PUT", "/users/"+itoa(f.uma.ID), map[string]any{"profileId": nil, "canManage": true, "householdId": f.b})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[webHouseholdUserResp](t, w); got.CanManage {
		t.Fatalf("user = %+v", got)
	}
	if u, _ := f.e.api.users.Get(t.Context(), f.uma.ID); u.CanManage || u.HouseholdID != f.a {
		t.Fatalf("user = %+v", u)
	}
}

// userRoutes are the routes on one user of the household.
func userRoutes(id int64) []struct {
	method, path string
	body         any
} {
	u := "/users/" + itoa(id)
	return []struct {
		method, path string
		body         any
	}{
		{"PUT", u, map[string]any{"profileId": nil}},
		{"DELETE", u, nil},
		{"POST", u + "/password-link", map[string]any{}},
		{"DELETE", u + "/sessions", nil},
	}
}

func TestCannotTouchManagers(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	for _, target := range []users.User{f.max, f.mia} {
		for _, r := range userRoutes(target.ID) {
			w := f.do(r.method, r.path, r.body)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s: status %d, want 403 (%s)", r.method, r.path, w.Code, w.Body)
				continue
			}
			wantError(t, w, "user_is_manager")
		}
	}
	for _, u := range []users.User{f.max, f.mia} {
		if got, err := f.e.api.users.Get(t.Context(), u.ID); err != nil || !got.CanManage {
			t.Fatalf("%s = %+v, %v", u.Username, got, err)
		}
	}
	wantStatus(t, f.e.webDo("GET", "/me", nil, withCookie(f.cm)), http.StatusOK)
}

func TestUserOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	for _, r := range userRoutes(f.xan.ID) {
		w := f.do(r.method, r.path, r.body)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s: status %d, want 404 (%s)", r.method, r.path, w.Code, w.Body)
			continue
		}
		wantError(t, w, "not_found")
	}
	if _, err := f.e.api.users.Get(t.Context(), f.xan.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveHouseholdUser(t *testing.T) {
	f := newHouseholdFixture(t)
	c := f.e.webCookie("uma")
	wantStatus(t, f.do("DELETE", "/users/"+itoa(f.uma.ID)+"/sessions", nil), http.StatusNoContent)
	wantStatus(t, f.e.webDo("GET", "/me", nil, withCookie(c)), http.StatusUnauthorized)
	wantStatus(t, f.do("DELETE", "/users/"+itoa(f.uma.ID), nil), http.StatusNoContent)
	if _, err := f.e.api.users.Get(t.Context(), f.uma.ID); err == nil {
		t.Fatal("user survived")
	}
	if ev := f.e.eventsOf("user_removed"); len(ev) != 1 || ev[0].Data["username"] != "uma" || ev[0].Data["byUser"] != "mia" {
		t.Fatalf("user_removed events = %+v", ev)
	}
	wantError(t, f.do("DELETE", "/users/"+itoa(f.uma.ID), nil), "not_found")
}

func TestInviteOwnHouseholdOnly(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	w := f.do("POST", "/invitations", map[string]any{"label": " Grandma ", "profileId": nil, "canManage": true,
		"householdId": f.b, "newHouseholdName": "Z", "libraryIds": []int64{f.e.lib}})
	wantStatus(t, w, http.StatusCreated)
	got := decodeBody[struct {
		Invitation struct {
			ID        int64   `json:"id"`
			Label     string  `json:"label"`
			ProfileID *int64  `json:"profileId"`
			CreatedBy *string `json:"createdBy"`
		} `json:"invitation"`
		URL string `json:"url"`
	}](t, w)
	if got.Invitation.Label != "Grandma" || got.Invitation.ProfileID != nil || got.Invitation.CreatedBy == nil ||
		*got.Invitation.CreatedBy != "mia" || !strings.HasPrefix(got.URL, testWebURL+"/web/invite/") {
		t.Fatalf("answer = %+v", got)
	}
	var hh, byUser int64
	var manage bool
	var newName string
	if err := f.e.db.QueryRow(`SELECT household_id, can_manage, new_household_name, created_by_user
		FROM invitations WHERE id = ?`, got.Invitation.ID).Scan(&hh, &manage, &newName, &byUser); err != nil {
		t.Fatal(err)
	}
	if hh != f.a || manage || newName != "" || byUser != f.mia.ID {
		t.Fatalf("stored: household %d, canManage %v, new %q, user %d", hh, manage, newName, byUser)
	}
	var libs int
	if err := f.e.db.QueryRow(`SELECT COUNT(*) FROM invitation_libraries WHERE invitation_id = ?`, got.Invitation.ID).Scan(&libs); err != nil || libs != 0 {
		t.Fatalf("libraries = %d, %v", libs, err)
	}
	if ev := f.e.eventsOf("invitation_created"); len(ev) != 1 || ev[0].Data["household"] != "A" || ev[0].Data["byUser"] != "mia" {
		t.Fatalf("invitation_created events = %+v", ev)
	}
	// With a profile of the household.
	w = f.do("POST", "/invitations", map[string]any{"label": "Kid", "profileId": f.pa})
	wantStatus(t, w, http.StatusCreated)
	var profile int64
	if err := f.e.db.QueryRow(`SELECT profile_id FROM invitations WHERE id = ?`,
		decodeBody[struct {
			Invitation struct {
				ID int64 `json:"id"`
			} `json:"invitation"`
		}](t, w).Invitation.ID).Scan(&profile); err != nil || profile != f.pa {
		t.Fatalf("profile = %d, %v", profile, err)
	}
}

func TestInviteProfileOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	w := f.do("POST", "/invitations", map[string]any{"label": "x", "profileId": f.pb})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "profile_not_found")
}

func TestInviteWithoutAddress409(t *testing.T) {
	f := newHouseholdFixture(t)
	w := f.do("POST", "/invitations", map[string]any{"label": "x"})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "address_not_set")
}

func TestRevokeInvitationByOtherCreator(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	id := f.e.adminInvite("By admin", f.a)
	w := f.do("POST", "/invitations/"+itoa(id)+"/reissue", map[string]any{})
	wantStatus(t, w, http.StatusOK)
	if u := decodeBody[map[string]string](t, w)["url"]; !strings.HasPrefix(u, testWebURL+"/web/invite/") {
		t.Fatalf("url = %q", u)
	}
	wantStatus(t, f.do("DELETE", "/invitations/"+itoa(id), nil), http.StatusNoContent)
	wantError(t, f.do("DELETE", "/invitations/"+itoa(id), nil), "invitation_not_found")
}

func TestRevokeInvitationOtherHousehold404(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	id := f.e.adminInvite("For B", f.b)
	for _, r := range []struct{ method, path string }{
		{"DELETE", "/invitations/" + itoa(id)},
		{"POST", "/invitations/" + itoa(id) + "/reissue"},
	} {
		w := f.do(r.method, r.path, map[string]any{})
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "invitation_not_found")
	}
	if open, _ := f.e.api.users.OpenInvitations(t.Context(), f.b); len(open) != 1 {
		t.Fatalf("open invitations of B = %+v", open)
	}
}

func TestHouseholdPasswordLinkURL(t *testing.T) {
	f := newHouseholdFixture(t, withWebURL)
	w := f.do("POST", "/users/"+itoa(f.pia.ID)+"/password-link", map[string]any{})
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expiresAt"`
	}](t, w)
	if !strings.HasPrefix(got.URL, testWebURL+"/web/password/") || got.ExpiresAt.IsZero() {
		t.Fatalf("answer = %+v", got)
	}
}
