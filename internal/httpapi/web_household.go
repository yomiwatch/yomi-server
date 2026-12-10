package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// A user who may manage their household manages its profiles, its other
// users and its invitations here (/api/v1/web/household/...; every route
// requireManager). Everything is limited to the caller's own household: an
// id of another household is a 404 with the resource's code, and users
// who may manage (the caller too) are left to the server admin (403
// user_is_manager). A user never gives out the manage right nor invites
// to another or a new household: such body fields are ignored.

type webProfileJSON struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	HasPin bool   `json:"hasPin"`
	MaxAge *int   `json:"maxAge"` // null: no limit
	// KidsOnly: see adminProfileJSON.
	KidsOnly bool `json:"kidsOnly"`
	// HideSpoilers: episodes not watched yet show no image or description.
	HideSpoilers bool `json:"hideSpoilers"`
	// AudioLanguage, SubtitleMode and SubtitleLanguage: see adminProfileJSON.
	AudioLanguage    string `json:"audioLanguage"`
	SubtitleMode     string `json:"subtitleMode"`
	SubtitleLanguage string `json:"subtitleLanguage"`
}

type webHouseholdUserJSON struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	ProfileID   *int64     `json:"profileId"` // null: the whole household
	CanManage   bool       `json:"canManage"`
	IsAdmin     bool       `json:"isAdmin"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	Locked      bool       `json:"locked"`
	Self        bool       `json:"self"`
}

type webInvitationJSON struct {
	ID        int64     `json:"id"`
	Label     string    `json:"label"`
	ProfileID *int64    `json:"profileId"` // null: the whole household
	CreatedBy *string   `json:"createdBy"` // null when that account is gone
	ExpiresAt time.Time `json:"expiresAt"`
}

func (a *API) toWebHouseholdUser(u users.User, self int64) webHouseholdUserJSON {
	j := a.toUserJSON(u)
	return webHouseholdUserJSON{ID: j.ID, Username: j.Username, ProfileID: j.ProfileID, CanManage: j.CanManage, IsAdmin: u.IsAdmin,
		LastLoginAt: j.LastLoginAt, Locked: j.Locked, Self: u.ID == self}
}

func toWebInvitation(inv users.Invitation, createdBy *string) webInvitationJSON {
	j := webInvitationJSON{ID: inv.ID, Label: inv.Label, CreatedBy: createdBy, ExpiresAt: inv.ExpiresAt.UTC()}
	if inv.ProfileID != 0 {
		id := inv.ProfileID
		j.ProfileID = &id
	}
	return j
}

// withByUser adds byUser (the username) to an event's data when a user of
// the web version makes the change.
func withByUser(ctx context.Context, data map[string]any) map[string]any {
	if wu, ok := ctx.Value(webUserKey{}).(webUser); ok {
		data["byUser"] = wu.user.Username
	}
	return data
}

// isOwnProfile reports whether profile id belongs to the caller's household.
func (a *API) isOwnProfile(r *http.Request, id int64) (bool, error) {
	return a.exists(r.Context(), `SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ? AND household_id = ?)`,
		id, currentUser(r).user.HouseholdID)
}

// ownProfile reports whether profile id belongs to the caller's household;
// otherwise it writes 404 profile_not_found (or an internal error).
func (a *API) ownProfile(w http.ResponseWriter, r *http.Request, id int64) bool {
	ok, err := a.isOwnProfile(r, id)
	if err != nil {
		a.internal(w, err)
		return false
	}
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
	}
	return ok
}

// pathProfile returns the {id} of the path when it is a profile of the
// caller's household.
func (a *API) pathProfile(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok || !a.ownProfile(w, r, id) {
		return 0, false
	}
	return id, true
}

// pathUser returns the user {id} of the path when it is a user of the
// caller's household who may not manage it: 404 not_found otherwise, 403
// user_is_admin for a server administrator, 403 user_is_manager for a
// managing user (the caller too).
func (a *API) pathUser(w http.ResponseWriter, r *http.Request) (users.User, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return users.User{}, false
	}
	u, err := a.users.Get(r.Context(), id)
	switch {
	case errors.Is(err, users.ErrNotFound), err == nil && u.HouseholdID != currentUser(r).user.HouseholdID:
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "this user does not exist")
		return users.User{}, false
	case err != nil:
		a.internal(w, err)
		return users.User{}, false
	case u.IsAdmin:
		writeError(w, http.StatusForbidden, apierr.CodeUserIsAdmin, "the user is a server administrator; only another server administrator changes them")
		return users.User{}, false
	case u.CanManage:
		writeError(w, http.StatusForbidden, apierr.CodeUserIsManager, "the user may manage the household; only the server admin changes them")
		return users.User{}, false
	}
	return u, true
}

// pathInvitation returns the {id} of the path when it is an open
// invitation of the caller's household (whoever made it); otherwise 404
// invitation_not_found.
func (a *API) pathInvitation(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	open, err := a.users.OpenInvitations(r.Context(), currentUser(r).user.HouseholdID)
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	if !slices.ContainsFunc(open, func(inv users.Invitation) bool { return inv.ID == id }) {
		writeError(w, http.StatusNotFound, apierr.CodeInvitationNotFound, "this invitation does not exist or is no longer open")
		return 0, false
	}
	return id, true
}

// webHousehold: GET /web/household → the household with its profiles,
// users and open invitations, and the ages a profile limit can have.
func (a *API) webHousehold(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := currentUser(r).user
	hh := me.HouseholdID
	rows, err := a.rd.QueryContext(ctx, `SELECT id, name, color, pin_hash IS NOT NULL, max_age, kids_only, hide_spoilers,
		audio_language, subtitle_mode, subtitle_language FROM profiles WHERE household_id = ? ORDER BY id`, hh)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	profiles := []webProfileJSON{}
	for rows.Next() {
		var p webProfileJSON
		var maxAge sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.HasPin, &maxAge, &p.KidsOnly, &p.HideSpoilers,
			&p.AudioLanguage, &p.SubtitleMode, &p.SubtitleLanguage); err != nil {
			a.internal(w, err)
			return
		}
		if maxAge.Valid {
			v := int(maxAge.Int64)
			p.MaxAge = &v
		}
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	rows.Close()
	list, err := a.users.List(ctx, hh)
	if err != nil {
		a.internal(w, err)
		return
	}
	us := make([]webHouseholdUserJSON, 0, len(list))
	for _, u := range list {
		us = append(us, a.toWebHouseholdUser(u, me.ID))
	}
	open, err := a.users.OpenInvitations(ctx, hh)
	if err != nil {
		a.internal(w, err)
		return
	}
	names, err := a.invitationCreators(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}
	invs := make([]webInvitationJSON, 0, len(open))
	for _, inv := range open {
		var by *string
		if n, ok := names[inv.ID]; ok {
			by = &n
		}
		invs = append(invs, toWebInvitation(inv, by))
	}
	// The age limits and labels of the server's rating country, the same the
	// admin UI's profile dialog offers.
	country := a.ratingCountry(ctx)
	system, _ := tmdb.RatingSystemOf(country)
	writeJSON(w, http.StatusOK, map[string]any{
		"household":    map[string]any{"id": hh, "name": a.householdNameOf(ctx, hh)},
		"ages":         tmdb.LimitAges(country),
		"ratingSystem": system,
		"profiles":     profiles,
		"users":        us,
		"invitations":  invs,
	})
}

// webCreateProfile: POST /web/household/profiles {name, color?, pin?,
// maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?} adds a profile to the caller's household.
func (a *API) webCreateProfile(w http.ResponseWriter, r *http.Request) {
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	if b.Name == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeProfileNameRequired, "name is missing")
		return
	}
	if !checkProfile(w, &b) {
		return
	}
	p, err := a.insertProfile(r.Context(), currentUser(r).user.HouseholdID, &b)
	if err != nil {
		a.pinError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, webProfileJSON{ID: p.ID, Name: p.Name, Color: p.Color, HasPin: p.HasPin, MaxAge: p.MaxAge, KidsOnly: p.KidsOnly, HideSpoilers: p.HideSpoilers,
		AudioLanguage: p.AudioLanguage, SubtitleMode: p.SubtitleMode, SubtitleLanguage: p.SubtitleLanguage})
}

// webUpdateProfile: PUT /web/household/profiles/{id} {name?, color?,
// maxAge?, kidsOnly?, hideSpoilers?, audioLanguage?, subtitleMode?, subtitleLanguage?}; playback that is no longer allowed stops.
func (a *API) webUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathProfile(w, r)
	if !ok {
		return
	}
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	b.HouseholdID = nil // a profile stays in the household
	if !checkProfile(w, &b) {
		return
	}
	if err := a.changeProfile(r.Context(), id, &b); err != nil {
		a.pinError(w, err)
		return
	}
	if b.MaxAge != nil || b.KidsOnly != nil {
		a.stopDisallowedPlays(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

// webDeleteProfile: DELETE /web/household/profiles/{id}, with its users
// and locked TVs.
func (a *API) webDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathProfile(w, r)
	if !ok {
		return
	}
	if err := a.removeProfile(r.Context(), id); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webProfileDependents: GET /web/household/profiles/{id}/dependents, for
// the confirmation before deleting a profile.
func (a *API) webProfileDependents(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathProfile(w, r)
	if !ok {
		return
	}
	us, devs, err := a.profileDependents(r.Context(), id)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": us, "devices": devs})
}

// webSetPIN: PUT /web/household/profiles/{id}/pin {pin}.
func (a *API) webSetPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathProfile(w, r)
	if !ok {
		return
	}
	var b struct {
		Pin string `json:"pin"`
	}
	if !decode(w, r, &b) {
		return
	}
	if err := a.auth.SetPIN(r.Context(), id, b.Pin); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webClearPIN: DELETE /web/household/profiles/{id}/pin.
func (a *API) webClearPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathProfile(w, r)
	if !ok {
		return
	}
	if err := a.auth.ClearPIN(r.Context(), id); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webUpdateUser: PUT /web/household/users/{id} {profileId|null} ties the
// user to a profile of the household or (null) to the whole household;
// a change ends the user's sessions and browser devices.
func (a *API) webUpdateUser(w http.ResponseWriter, r *http.Request) {
	u, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	var body struct {
		ProfileID *int64 `json:"profileId"`
	}
	if !decode(w, r, &body) {
		return
	}
	me := currentUser(r).user
	b := users.Binding{HouseholdID: me.HouseholdID}
	if body.ProfileID != nil {
		if !a.ownProfile(w, r, *body.ProfileID) {
			return
		}
		b.ProfileID = *body.ProfileID
	}
	ctx := r.Context()
	if err := a.users.SetBinding(ctx, u.ID, b); err != nil {
		a.userError(w, err)
		return
	}
	a.stopDisallowedPlays(ctx) // of the browser devices that ended
	u, err := a.users.Get(ctx, u.ID)
	if err != nil {
		a.userError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.toWebHouseholdUser(u, me.ID))
}

// webDeleteUser: DELETE /web/household/users/{id}.
func (a *API) webDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := a.users.Delete(ctx, u.ID); err != nil {
		a.userError(w, err)
		return
	}
	a.stopDisallowedPlays(ctx) // of the user's browser devices
	a.event(ctx, events.Event{Kind: events.KindUserRemoved, Data: withByUser(ctx, map[string]any{"username": u.Username})})
	w.WriteHeader(http.StatusNoContent)
}

// webUserPasswordLink: POST /web/household/users/{id}/password-link →
// {url, expiresAt}; an earlier unused link stops working.
func (a *API) webUserPasswordLink(w http.ResponseWriter, r *http.Request) {
	u, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	base, ok := a.webURL(w)
	if !ok {
		return
	}
	tok, expires, err := a.users.CreatePasswordLink(r.Context(), u.ID)
	if err != nil {
		a.userError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": base + "/password/" + tok, "expiresAt": expires.UTC()})
}

// webRevokeUserSessions: DELETE /web/household/users/{id}/sessions signs
// the user out everywhere.
func (a *API) webRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	u, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	if err := a.users.RevokeAll(r.Context(), u.ID); err != nil {
		a.internal(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the user's browser devices
	w.WriteHeader(http.StatusNoContent)
}

// webCreateInvitation: POST /web/household/invitations {label,
// profileId|null} invites someone to the caller's household, without the
// manage right → 201 {invitation, url}.
func (a *API) webCreateInvitation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label     string `json:"label"`
		ProfileID *int64 `json:"profileId"`
	}
	if !decode(w, r, &body) {
		return
	}
	me := currentUser(r).user
	n := users.NewInvitation{Label: strings.TrimSpace(body.Label), HouseholdID: me.HouseholdID, CreatedByUser: me.ID}
	if body.ProfileID != nil {
		if !a.ownProfile(w, r, *body.ProfileID) {
			return
		}
		n.ProfileID = *body.ProfileID
	}
	base, ok := a.webURL(w)
	if !ok {
		return
	}
	ctx := r.Context()
	inv, tok, err := a.users.CreateInvitation(ctx, n)
	if err != nil {
		a.userError(w, err)
		return
	}
	a.event(ctx, events.Event{Kind: events.KindInvitationCreated,
		Data: withByUser(ctx, map[string]any{"label": inv.Label, "household": a.householdNameOf(ctx, inv.HouseholdID)})})
	by := me.Username
	writeJSON(w, http.StatusCreated, map[string]any{"invitation": toWebInvitation(inv, &by), "url": base + "/invite/" + tok})
}

// webReissueInvitation: POST /web/household/invitations/{id}/reissue →
// {url}; the old link stops working.
func (a *API) webReissueInvitation(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathInvitation(w, r)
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

// webRevokeInvitation: DELETE /web/household/invitations/{id} withdraws
// an open invitation of the household, whoever made it.
func (a *API) webRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathInvitation(w, r)
	if !ok {
		return
	}
	if err := a.users.RevokeInvitation(r.Context(), id); err != nil {
		a.invitationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
