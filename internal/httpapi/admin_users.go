package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// The server administrator (a user with is_admin, see requireAdmin)
// manages every user: moves them to another household, ties them to a
// profile, lets them manage, ends their sessions, gives out password links
// and invitations.

type userJSON struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	HouseholdID int64      `json:"householdId"`
	ProfileID   *int64     `json:"profileId"`
	CanManage   bool       `json:"canManage"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	// Locked: sign-ins are locked after too many wrong passwords.
	Locked bool `json:"locked"`
	// IsAdmin: server administrator.
	IsAdmin bool `json:"isAdmin"`
	// MustChangePassword: the password is a temporary one that must be
	// changed first.
	MustChangePassword bool `json:"mustChangePassword"`
}

func (a *API) toUserJSON(u users.User) userJSON {
	j := userJSON{ID: u.ID, Username: u.Username, HouseholdID: u.HouseholdID, CanManage: u.CanManage,
		CreatedAt: u.CreatedAt.UTC(), Locked: a.users.Locked(u.Username),
		IsAdmin: u.IsAdmin, MustChangePassword: u.MustChangePassword}
	if u.ProfileID != 0 {
		id := u.ProfileID
		j.ProfileID = &id
	}
	if u.LastLoginAt != nil {
		t := u.LastLoginAt.UTC()
		j.LastLoginAt = &t
	}
	return j
}

type invitationJSON struct {
	ID               int64     `json:"id"`
	Label            string    `json:"label"`
	HouseholdID      *int64    `json:"householdId"` // null: a new household is made
	NewHouseholdName string    `json:"newHouseholdName"`
	LibraryIDs       []int64   `json:"libraryIds"`
	ProfileID        *int64    `json:"profileId"`
	CanManage        bool      `json:"canManage"`
	CreatedAt        time.Time `json:"createdAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	// CreatedBy is the name of the user who made it (null when that
	// account is gone).
	CreatedBy *string `json:"createdBy"`
}

func toInvitationJSON(inv users.Invitation, createdBy *string) invitationJSON {
	j := invitationJSON{ID: inv.ID, Label: inv.Label, NewHouseholdName: inv.NewHouseholdName, LibraryIDs: inv.LibraryIDs,
		CanManage: inv.CanManage, CreatedAt: inv.CreatedAt.UTC(), ExpiresAt: inv.ExpiresAt.UTC(), CreatedBy: createdBy}
	if j.LibraryIDs == nil {
		j.LibraryIDs = []int64{}
	}
	if inv.HouseholdID != 0 {
		id := inv.HouseholdID
		j.HouseholdID = &id
	}
	if inv.ProfileID != 0 {
		id := inv.ProfileID
		j.ProfileID = &id
	}
	return j
}

// userError answers the errors of package users with their API code;
// anything else is an internal error. A missing invitation is
// invitation_not_found, so callers only pass errors of user routes
// through it (see invitationError).
func (a *API) userError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, users.ErrNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "this user does not exist")
	case errors.Is(err, users.ErrInvalidBinding):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidBinding, "the household, profile and manage setting do not go together")
	case errors.Is(err, users.ErrUsernameTaken):
		writeError(w, http.StatusConflict, apierr.CodeUsernameTaken, "this username is already taken")
	case errors.Is(err, users.ErrCannotChangeOwnAdmin):
		writeError(w, http.StatusConflict, apierr.CodeCannotChangeOwnAdmin, "you cannot change your own server administrator right")
	case errors.Is(err, users.ErrLastAdmin):
		writeError(w, http.StatusConflict, apierr.CodeLastAdmin, "the last server administrator cannot be removed")
	default:
		a.internal(w, err)
	}
}

// invitationError is userError for the invitation routes.
func (a *API) invitationError(w http.ResponseWriter, err error) {
	if errors.Is(err, users.ErrNotFound) {
		writeError(w, http.StatusNotFound, apierr.CodeInvitationNotFound, "this invitation does not exist or is no longer open")
		return
	}
	a.userError(w, err)
}

// webURL returns the https address of the web app (base + /web) for links to users, or writes 409
// address_not_set and returns false.
func (a *API) webURL(w http.ResponseWriter) (string, bool) {
	var base string
	if a.cfg.WebURL != nil {
		base = strings.TrimRight(a.cfg.WebURL(), "/")
	}
	if base == "" {
		writeError(w, http.StatusConflict, apierr.CodeAddressNotSet, "no address is set up yet; choose one in the settings first")
		return "", false
	}
	return base + "/web", true
}

func (a *API) exists(ctx context.Context, query string, args ...any) (bool, error) {
	var ok bool
	err := a.rd.QueryRowContext(ctx, query, args...).Scan(&ok)
	return ok, err
}

// householdName returns the name of a household ("" if it is gone).
func (a *API) householdNameOf(ctx context.Context, id int64) string {
	var name string
	if err := a.rd.QueryRowContext(ctx, `SELECT name FROM households WHERE id = ?`, id).Scan(&name); err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.log.Warn("reading household name failed", "err", err)
	}
	return name
}

// userAdded records that a user accepted an invitation.
func (a *API) userAdded(ctx context.Context, u users.User) {
	a.event(ctx, events.Event{Kind: events.KindUserAdded,
		Data: map[string]any{"username": u.Username, "household": a.householdNameOf(ctx, u.HouseholdID)}})
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := a.users.List(r.Context(), 0)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]userJSON, 0, len(list))
	for _, u := range list {
		out = append(out, a.toUserJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// updateUser sets household, profile and manage right; when any changes
// the user's sessions and browser devices end.
func (a *API) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		HouseholdID int64  `json:"householdId"`
		ProfileID   *int64 `json:"profileId"`
		CanManage   bool   `json:"canManage"`
	}
	if !decode(w, r, &body) {
		return
	}
	b := users.Binding{HouseholdID: body.HouseholdID, CanManage: body.CanManage}
	if body.ProfileID != nil {
		b.ProfileID = *body.ProfileID
	}
	if !a.checkTargets(w, r.Context(), b.HouseholdID, b.ProfileID) {
		return
	}
	if err := a.users.SetBinding(r.Context(), id, b); err != nil {
		a.userError(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the browser devices that ended
	u, err := a.users.Get(r.Context(), id)
	if err != nil {
		a.userError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.toUserJSON(u))
}

// setUserAdmin: PUT /users/{id}/admin {isAdmin} grants or revokes the server
// administrator right of a whole-household user. Nobody changes their own.
func (a *API) setUserAdmin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		IsAdmin bool `json:"isAdmin"`
	}
	if !decode(w, r, &body) {
		return
	}
	ctx := r.Context()
	before, err := a.users.Get(ctx, id)
	if err != nil {
		a.userError(w, err)
		return
	}
	if err := a.users.SetAdmin(ctx, currentUser(r).user.ID, id, body.IsAdmin); err != nil {
		a.userError(w, err)
		return
	}
	u, err := a.users.Get(ctx, id)
	if err != nil {
		a.userError(w, err)
		return
	}
	if before.IsAdmin != body.IsAdmin { // only a real change is an event
		kind := events.KindAdminRevoked
		if body.IsAdmin {
			kind = events.KindAdminGranted
		}
		a.event(ctx, events.Event{Kind: kind, Data: withByUser(ctx, map[string]any{"username": u.Username})})
	}
	writeJSON(w, http.StatusOK, a.toUserJSON(u))
}

// checkTargets answers 404 for a household or profile that does not exist
// (a profile of another household is the store's invalid_binding).
func (a *API) checkTargets(w http.ResponseWriter, ctx context.Context, household, profile int64) bool {
	ok, err := a.exists(ctx, `SELECT EXISTS (SELECT 1 FROM households WHERE id = ?)`, household)
	if err != nil {
		a.internal(w, err)
		return false
	}
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return false
	}
	if profile != 0 {
		if ok, err = a.exists(ctx, `SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ?)`, profile); err != nil {
			a.internal(w, err)
			return false
		}
		if !ok {
			writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
			return false
		}
	}
	return true
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if id == currentUser(r).user.ID {
		// The last administrator is the more telling answer.
		if n, err := a.users.CountAdmins(r.Context()); err != nil {
			a.internal(w, err)
		} else if n <= 1 {
			a.userError(w, users.ErrLastAdmin)
		} else {
			writeError(w, http.StatusConflict, apierr.CodeCannotDeleteSelf, "you cannot delete your own account")
		}
		return
	}
	u, getErr := a.users.Get(r.Context(), id) // for the event; Delete reports a missing user
	if err := a.users.Delete(r.Context(), id); err != nil {
		a.userError(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the user's browser devices
	if getErr == nil {
		a.event(r.Context(), events.Event{Kind: events.KindUserRemoved, Data: map[string]any{"username": u.Username}})
	}
	w.WriteHeader(http.StatusNoContent)
}

// revokeUserSessions signs the user out everywhere.
func (a *API) revokeUserSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if _, err := a.users.Get(r.Context(), id); err != nil {
		a.userError(w, err)
		return
	}
	if err := a.users.RevokeAll(r.Context(), id); err != nil {
		a.internal(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the user's browser devices
	w.WriteHeader(http.StatusNoContent)
}

// createPasswordLink makes a single-use link with which the user sets a
// new password; an earlier unused link stops working.
func (a *API) createPasswordLink(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	base, ok := a.webURL(w)
	if !ok {
		return
	}
	tok, expires, err := a.users.CreatePasswordLink(r.Context(), id)
	if err != nil {
		a.userError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": base + "/password/" + tok, "expiresAt": expires.UTC()})
}

// invitationCreators maps the open invitations to the name of the user
// who made them.
func (a *API) invitationCreators(ctx context.Context) (map[int64]string, error) {
	rows, err := a.rd.QueryContext(ctx,
		`SELECT i.id, u.username
		 FROM invitations i
		 JOIN users u ON u.id = i.created_by_user
		 WHERE i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > ?`, a.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

func (a *API) listInvitations(w http.ResponseWriter, r *http.Request) {
	list, err := a.users.OpenInvitations(r.Context(), 0)
	if err != nil {
		a.internal(w, err)
		return
	}
	names, err := a.invitationCreators(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	out := make([]invitationJSON, 0, len(list))
	for _, inv := range list {
		var by *string
		if n, ok := names[inv.ID]; ok {
			by = &n
		}
		out = append(out, toInvitationJSON(inv, by))
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": out})
}

// createInvitation makes an invitation for an existing household, or for a
// new one (householdId null) with the libraries it gets. The link is only
// shown now (and again after a reissue).
func (a *API) createInvitation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label            string  `json:"label"`
		HouseholdID      *int64  `json:"householdId"`
		NewHouseholdName string  `json:"newHouseholdName"`
		LibraryIDs       []int64 `json:"libraryIds"`
		ProfileID        *int64  `json:"profileId"`
		CanManage        bool    `json:"canManage"`
	}
	if !decode(w, r, &body) {
		return
	}
	base, ok := a.webURL(w)
	if !ok {
		return
	}
	n := users.NewInvitation{Label: strings.TrimSpace(body.Label), NewHouseholdName: strings.TrimSpace(body.NewHouseholdName),
		CanManage: body.CanManage, CreatedByUser: currentUser(r).user.ID}
	if body.HouseholdID != nil {
		n.HouseholdID = *body.HouseholdID
	}
	if body.ProfileID != nil {
		n.ProfileID = *body.ProfileID
	}
	ctx := r.Context()
	if n.HouseholdID != 0 {
		if !a.checkTargets(w, ctx, n.HouseholdID, n.ProfileID) {
			return
		}
	} else if body.HouseholdID != nil {
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return
	} else {
		if utf8.RuneCountInString(n.NewHouseholdName) > maxHouseholdNameRunes {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidHouseholdName, "a household name must have 1 to 40 characters")
			return
		}
		for _, lib := range body.LibraryIDs {
			found, err := a.exists(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE id = ?)`, lib)
			if err != nil {
				a.internal(w, err)
				return
			}
			if !found {
				writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
				return
			}
		}
		n.LibraryIDs = body.LibraryIDs
	}
	inv, tok, err := a.users.CreateInvitation(ctx, n)
	if err != nil {
		a.userError(w, err)
		return
	}
	household := inv.NewHouseholdName
	if inv.HouseholdID != 0 {
		household = a.householdNameOf(ctx, inv.HouseholdID)
	}
	a.event(ctx, events.Event{Kind: events.KindInvitationCreated, Data: map[string]any{"label": inv.Label, "household": household}})
	by := currentUser(r).user.Username
	writeJSON(w, http.StatusCreated, map[string]any{"invitation": toInvitationJSON(inv, &by), "url": base + "/invite/" + tok})
}

// reissueInvitation gives an open invitation a new link (for when the
// link got lost); the old one stops working.
func (a *API) reissueInvitation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	base, ok := a.webURL(w)
	if !ok {
		return
	}
	tok, err := a.users.ReissueInvitation(r.Context(), id)
	if err != nil {
		a.invitationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": base + "/invite/" + tok})
}

func (a *API) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.users.RevokeInvitation(r.Context(), id); err != nil {
		a.invitationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
