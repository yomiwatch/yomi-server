package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/yomiwatch/yomi-server/internal/admins"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/events"
)

// adminContext is what requireAdmin puts in the request context: the
// signed-in administrator, its session and the session token.
type adminContext struct {
	admin   admins.Admin
	session admins.Session
	token   string
}

type adminContextKey struct{}

func withAdminContext(ctx context.Context, ac adminContext) context.Context {
	return context.WithValue(ctx, adminContextKey{}, ac)
}

// currentAdmin returns the adminContext of a request behind requireAdmin.
func currentAdmin(r *http.Request) adminContext {
	ac, _ := r.Context().Value(adminContextKey{}).(adminContext)
	return ac
}

// adminFromContext returns the signed-in administrator.
func adminFromContext(r *http.Request) admins.Admin { return currentAdmin(r).admin }

// sessionFromContext returns the session of the signed-in administrator.
func sessionFromContext(r *http.Request) admins.Session { return currentAdmin(r).session }

type adminJSON struct {
	ID                 int64      `json:"id"`
	Username           string     `json:"username"`
	MustChangePassword bool       `json:"mustChangePassword"`
	CreatedAt          time.Time  `json:"createdAt"`
	LastLoginAt        *time.Time `json:"lastLoginAt"`
}

// adminListJSON is an entry of GET /admins; you marks the caller.
type adminListJSON struct {
	adminJSON
	You bool `json:"you"`
}

// toAdminJSON converts ad, with times in UTC.
func toAdminJSON(ad admins.Admin) adminJSON {
	j := adminJSON{ID: ad.ID, Username: ad.Username, MustChangePassword: ad.MustChangePassword, CreatedAt: ad.CreatedAt.UTC()}
	if ad.LastLoginAt != nil {
		t := ad.LastLoginAt.UTC()
		j.LastLoginAt = &t
	}
	return j
}

type adminSessionJSON struct {
	ID           int64     `json:"id"`
	CreatedAt    time.Time `json:"createdAt"`
	LastSeenAt   time.Time `json:"lastSeenAt"`
	UserAgent    string    `json:"userAgent"`
	StaySignedIn bool      `json:"staySignedIn"`
	Current      bool      `json:"current"`
}

// adminError answers the errors of package admins with their API code;
// anything else is an internal error.
func (a *API) adminError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, admins.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "incorrect username or password")
	case errors.Is(err, admins.ErrAlreadySetUp):
		writeError(w, http.StatusConflict, apierr.CodeAlreadySetUp, "the server has already been set up")
	case errors.Is(err, admins.ErrUsernameTaken):
		writeError(w, http.StatusConflict, apierr.CodeUsernameTaken, "this username is already taken")
	case errors.Is(err, admins.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidUsername, "a username has 2 to 32 characters: a-z, 0-9, dot, dash or underscore")
	case errors.Is(err, admins.ErrPasswordTooShort):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordTooShort, "a password must have at least 8 characters")
	case errors.Is(err, admins.ErrPasswordUnchanged):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordUnchanged, "the new password must differ from the current one")
	case errors.Is(err, admins.ErrPasswordTooLong):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordTooLong, "a password can have at most 1024 bytes")
	case errors.Is(err, admins.ErrCannotDeleteSelf):
		writeError(w, http.StatusConflict, apierr.CodeCannotDeleteSelf, "you cannot delete your own account")
	case errors.Is(err, admins.ErrLastAdmin):
		writeError(w, http.StatusConflict, apierr.CodeLastAdmin, "the last administrator cannot be deleted")
	case errors.Is(err, admins.ErrNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeAdminNotFound, "this administrator does not exist")
	default:
		a.internal(w, err)
	}
}

// getMe returns the signed-in administrator, fresh from the database.
func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	ad, err := a.admins.Get(r.Context(), adminFromContext(r).ID)
	if err != nil {
		a.adminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAdminJSON(ad))
}

// changeMyPassword changes the own password after checking the current
// one, clears "must change password" and ends the other sessions. At most
// passwordLimit wrong current passwords per admin per passwordWindow.
func (a *API) changeMyPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	ac := currentAdmin(r)
	key := strconv.FormatInt(ac.admin.ID, 10)
	// The attempt is counted before the (slow) password check, so
	// concurrent wrong attempts cannot get past the limit; it is refunded
	// when the current password turns out to be right.
	if !a.passwordLimit.hit(key, passwordLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many wrong passwords, try again later")
		return
	}
	err := a.admins.ChangePassword(r.Context(), ac.admin.ID, body.CurrentPassword, body.NewPassword)
	if errors.Is(err, admins.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "the current password is incorrect")
		return
	}
	a.passwordLimit.refund(key, a.now())
	if err != nil {
		a.adminError(w, err)
		return
	}
	if err := a.admins.RevokeOthers(r.Context(), ac.admin.ID, ac.token); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listMySessions(w http.ResponseWriter, r *http.Request) {
	ac := currentAdmin(r)
	list, err := a.admins.Sessions(r.Context(), ac.admin.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]adminSessionJSON, 0, len(list))
	for _, s := range list {
		out = append(out, adminSessionJSON{ID: s.ID, CreatedAt: s.CreatedAt.UTC(), LastSeenAt: s.LastSeenAt.UTC(),
			UserAgent: s.UserAgent, StaySignedIn: s.StaySignedIn, Current: s.ID == ac.session.ID})
	}
	writeJSON(w, http.StatusOK, out)
}

// revokeMySessions: DELETE /me/sessions?others=true ends all own sessions
// except this one. Without others=true it is not a route (404), so a bare
// DELETE never signs everything out by accident.
func (a *API) revokeMySessions(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("others") != "true" {
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
		return
	}
	ac := currentAdmin(r)
	if err := a.admins.RevokeOthers(r.Context(), ac.admin.ID, ac.token); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// revokeMySession ends one own session; ending the current one signs out.
func (a *API) revokeMySession(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ac := currentAdmin(r)
	err := a.admins.RevokeSession(r.Context(), ac.admin.ID, id)
	if errors.Is(err, admins.ErrNotFound) {
		writeError(w, http.StatusNotFound, apierr.CodeAdminSessionNotFound, "this session does not exist")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if id == sessionFromContext(r).ID {
		a.clearAdminCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listAdmins(w http.ResponseWriter, r *http.Request) {
	me := adminFromContext(r)
	list, err := a.admins.List(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]adminListJSON, 0, len(list))
	for _, ad := range list {
		out = append(out, adminListJSON{adminJSON: toAdminJSON(ad), You: ad.ID == me.ID})
	}
	writeJSON(w, http.StatusOK, out)
}

// createAdmin adds an administrator with a temporary password, which is
// returned once (and never logged); it must be changed at the first
// sign-in.
func (a *API) createAdmin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
	}
	if !decode(w, r, &body) {
		return
	}
	username, err := admins.NormalizeUsername(body.Username)
	if err != nil {
		a.adminError(w, err)
		return
	}
	temp, err := admins.TemporaryPassword()
	if err != nil {
		a.internal(w, err)
		return
	}
	ad, err := a.admins.Create(r.Context(), username, temp, true)
	if err != nil {
		a.adminError(w, err)
		return
	}
	a.event(r.Context(), events.Event{Kind: events.KindAdminAdded, Data: map[string]any{"username": ad.Username}})
	writeJSON(w, http.StatusCreated, map[string]any{"admin": toAdminJSON(ad), "temporaryPassword": temp})
}

// deleteAdmin removes another administrator (never yourself or the last).
func (a *API) deleteAdmin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	target, getErr := a.admins.Get(r.Context(), id) // for the event; Delete reports a missing admin
	if err := a.admins.Delete(r.Context(), adminFromContext(r).ID, id); err != nil {
		a.adminError(w, err)
		return
	}
	if getErr == nil {
		a.event(r.Context(), events.Event{Kind: events.KindAdminRemoved, Data: map[string]any{"username": target.Username}})
	}
	w.WriteHeader(http.StatusNoContent)
}

// resetAdminPassword gives another administrator a new temporary password
// and ends all its sessions; your own password you change with
// PUT /me/password.
func (a *API) resetAdminPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if id == adminFromContext(r).ID {
		// A reset would skip the current-password check of a change.
		writeError(w, http.StatusConflict, apierr.CodeCannotResetSelf, "you cannot reset your own password; change it with PUT /me/password")
		return
	}
	temp, err := a.admins.ResetPassword(r.Context(), id)
	if err != nil {
		a.adminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"temporaryPassword": temp})
}
