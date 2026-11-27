package httpapi

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

func (e *env) adminID() int64 {
	e.t.Helper()
	return e.adminSession(withUserCookie(e.adminCookie)).User.ID
}

func TestGrantAdmin(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	anna := e.newUser("anna", 1, 0, false)
	ck := e.webCookie("anna")
	wantStatus(t, e.as(ck, "GET", "/users", nil), http.StatusForbidden)

	w := e.adminDo("PUT", "/users/"+strconv.FormatInt(anna.ID, 10)+"/admin", map[string]any{"isAdmin": true})
	wantStatus(t, w, http.StatusOK)
	if u := decodeBody[userResp](t, w); !u.IsAdmin {
		t.Fatalf("response: %s", w.Body)
	}
	if s := e.adminSession(withUserCookie(ck)); s.User == nil || !s.User.IsAdmin {
		t.Fatalf("session: %+v", s)
	}
	wantStatus(t, e.as(ck, "GET", "/users", nil), http.StatusOK)
	evs := e.eventsOf("admin_granted")
	if len(evs) != 1 || evs[0].Data["username"] != "anna" || evs[0].Data["byUser"] != "admin" {
		t.Fatalf("events: %+v", evs)
	}
}

func TestGrantAdminErrors(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	p := e.profileIn("Kid", 1)
	bound := e.newUser("kid", 1, p, false)
	w := e.adminDo("PUT", "/users/"+strconv.FormatInt(bound.ID, 10)+"/admin", map[string]any{"isAdmin": true})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, apierr.CodeInvalidBinding)
	w = e.adminDo("PUT", "/users/9999/admin", map[string]any{"isAdmin": true})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, apierr.CodeNotFound)
}

func TestRevokeAdmin(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	anna := e.newUser("anna", 1, 0, false)
	path := "/users/" + strconv.FormatInt(anna.ID, 10) + "/admin"
	wantStatus(t, e.adminDo("PUT", path, map[string]any{"isAdmin": true}), http.StatusOK)
	ck := e.webCookie("anna")

	// Nobody changes their own right.
	w := e.as(ck, "PUT", "/users/"+strconv.FormatInt(anna.ID, 10)+"/admin", map[string]any{"isAdmin": false})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeCannotChangeOwnAdmin)

	w = e.adminDo("PUT", path, map[string]any{"isAdmin": false})
	wantStatus(t, w, http.StatusOK)
	if evs := e.eventsOf("admin_revoked"); len(evs) != 1 || evs[0].Data["username"] != "anna" || evs[0].Data["byUser"] != "admin" {
		t.Fatalf("events: %+v", evs)
	}
	wantStatus(t, e.as(ck, "GET", "/users", nil), http.StatusForbidden)
}

func TestLastAdminProtected(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	h2 := e.household("Flat")
	e.newUser("anna", h2, 0, false)
	id := strconv.FormatInt(e.adminID(), 10)

	w := e.adminDo("DELETE", "/users/"+id, nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeLastAdmin)

	w = e.adminDo("DELETE", "/households/1", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeLastAdmin)

	p := e.profileIn("Me", 1)
	w = e.adminDo("PUT", "/users/"+id, map[string]any{"householdId": 1, "profileId": p, "canManage": false})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, apierr.CodeInvalidBinding)

}

func TestDeleteSelfRefused(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	anna := e.newUser("anna", 1, 0, false)
	wantStatus(t, e.adminDo("PUT", "/users/"+strconv.FormatInt(anna.ID, 10)+"/admin", map[string]any{"isAdmin": true}), http.StatusOK)
	w := e.adminDo("DELETE", "/users/"+strconv.FormatInt(e.adminID(), 10), nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeCannotDeleteSelf)
}

func TestManagerCannotTouchAdmin(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.newUser("mgr", 1, 0, true)
	ck := e.confirmedCookie("mgr")
	id := strconv.FormatInt(e.adminID(), 10)
	for _, r := range [][2]string{{"PUT", ""}, {"DELETE", ""}, {"POST", "/password-link"}, {"DELETE", "/sessions"}} {
		w := e.webDo(r[0], "/household/users/"+id+r[1], map[string]any{"profileId": nil}, withUserCookie(ck))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeUserIsAdmin)
	}
}

func TestManagerCannotRemoveAdminBrowser(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	e.newUser("mgr", 1, 0, true)
	ck := e.confirmedCookie("mgr")
	var dev int64
	if err := e.db.QueryRow(`SELECT d.id FROM devices d JOIN users u ON u.id = d.user_id WHERE u.username = 'admin' AND d.kind = 'browser'`).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	w := e.webDo("DELETE", "/devices/"+strconv.FormatInt(dev, 10), nil, withUserCookie(ck))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeUserIsAdmin)
	if !e.deviceExists(dev) {
		t.Fatal("device was removed")
	}
}

func TestSetAdminNoChangeNoEvent(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	anna := e.newUser("anna", 1, 0, false)
	path := "/users/" + strconv.FormatInt(anna.ID, 10) + "/admin"
	wantStatus(t, e.adminDo("PUT", path, map[string]any{"isAdmin": false}), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", path, map[string]any{"isAdmin": true}), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", path, map[string]any{"isAdmin": true}), http.StatusOK)
	if n := len(e.eventsOf("admin_granted")); n != 1 {
		t.Fatalf("granted events = %d", n)
	}
	if n := len(e.eventsOf("admin_revoked")); n != 0 {
		t.Fatalf("revoked events = %d", n)
	}
}
