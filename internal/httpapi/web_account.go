package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// requireManager is requireUser for users who may manage their household
// (a server administrator may too: that right implies every other)
// (otherwise 403 not_household_manager).
func (a *API) requireManager(next http.HandlerFunc) http.Handler {
	return a.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !managesHousehold(currentUser(r).user) {
			writeError(w, http.StatusForbidden, apierr.CodeNotHouseholdManager, "only a household manager can do this")
			return
		}
		next(w, r)
	})
}

// requireConfirmed lets a request through only when the user's session
// was confirmed with their password in the last 10 minutes (otherwise 403
// password_confirmation_required). It goes inside requireUser. Changes to
// the household and TV locks need it, so a signed-in browser left open
// ("stay signed in") does not let anyone remove a PIN or an age limit.
func (a *API) requireConfirmed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.sessionConfirmed(r) {
			writeConfirmationRequired(w)
			return
		}
		next(w, r)
	}
}

func (a *API) sessionConfirmed(r *http.Request) bool {
	return currentUser(r).session.Confirmed(a.now())
}

func writeConfirmationRequired(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, apierr.CodePasswordConfirmationRequired, "confirm your password first")
}

// webConfirmPassword: POST /web/me/confirm-password {password} confirms
// the current session for 10 minutes (see requireConfirmed). Wrong
// passwords count toward the same per-user limit as webChangePassword,
// and toward the user's lockout (see lockedOut).
func (a *API) webConfirmPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	wu := currentUser(r)
	key := strconv.FormatInt(wu.user.ID, 10)
	if !a.userPasswordLimit.hit(key, passwordLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many wrong passwords, try again in a minute")
		return
	}
	err := a.users.ConfirmPassword(r.Context(), wu.session, body.Password)
	if errors.Is(err, users.ErrTooManyAttempts) {
		a.lockedOut(w, r, wu)
		return
	}
	if errors.Is(err, users.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "the password is incorrect")
		return
	}
	a.userPasswordLimit.refund(key, a.now())
	switch {
	case errors.Is(err, users.ErrNoSession):
		writeError(w, http.StatusUnauthorized, apierr.CodeUserUnauthorized, "not signed in")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webServer: GET /web/server → {name, rememberUrl}, for the sign-in page.
// rememberUrl is Yomi Connect's page that remembers this server in the
// browser: only in Connect mode with a hostname there, and only for a
// request that came in over https on the Connect name itself (Connect
// accepts no http server or back URL, so http://<ip> would end on its
// refusal page). Not in custom-URL
// mode (Connect accepts a custom URL only after its proof, so the pass
// would end on Connect's 400 page) nor unset mode (Connect never knows IP
// or .local origins).
func (a *API) webServer(w http.ResponseWriter, r *http.Request) {
	remember := ""
	if a.address().mode == AddressConnect && a.cfg.Connect != nil && a.cfg.Connect.Hostname() != "" && a.onConnectName(r) {
		remember = strings.TrimRight(a.cfg.ConnectURL, "/") + "/remember"
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": a.serverName(r.Context()), "rememberUrl": remember})
}

// lockedOut answers a password check the user's lockout refused (10 wrong
// passwords of all their sessions in 15 minutes): the session ends, with
// its browser device, so whoever is guessing has to sign in again, and the
// answer is 429 rate_limited.
func (a *API) lockedOut(w http.ResponseWriter, r *http.Request, wu webUser) {
	if err := a.users.RevokeToken(r.Context(), wu.token); err != nil {
		a.internal(w, err)
		return
	}
	if err := a.deleteBrowserDevice(r.Context(), wu.session.DeviceID); err != nil {
		a.internal(w, err)
		return
	}
	a.clearUserCookie(w, r)
	writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many wrong passwords, sign in again later")
}

// webChangePassword: PUT /web/me/password {currentPassword, newPassword}
// ends the user's other sessions and browser devices. At most
// passwordLimit wrong current passwords per user per minute; they also
// count toward the user's lockout (see lockedOut).
func (a *API) webChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	wu := currentUser(r)
	key := strconv.FormatInt(wu.user.ID, 10)
	// Counted before the (slow) check, so concurrent wrong attempts cannot
	// get past the limit; refunded when the current password is right.
	if !a.userPasswordLimit.hit(key, passwordLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many wrong passwords, try again in a minute")
		return
	}
	err := a.users.ChangePassword(r.Context(), wu.user.ID, body.CurrentPassword, body.NewPassword)
	if errors.Is(err, users.ErrTooManyAttempts) {
		a.lockedOut(w, r, wu)
		return
	}
	if errors.Is(err, users.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "the current password is incorrect")
		return
	}
	a.userPasswordLimit.refund(key, a.now())
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	if err := a.users.RevokeOthers(r.Context(), wu.user.ID, wu.token); err != nil {
		a.internal(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the browser devices that ended
	w.WriteHeader(http.StatusNoContent)
}

type webDeviceJSON struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"` // "tv" or "browser"
	LockedProfileID *int64 `json:"lockedProfileId"`
	// LockedProfileName is the name of the locked profile, null when none.
	LockedProfileName *string   `json:"lockedProfileName"`
	LastSeen          time.Time `json:"lastSeen"`
	Current           bool      `json:"current"`
	Username          *string   `json:"username"` // of a browser device
	CanRemove         bool      `json:"canRemove"`
	CanLock           bool      `json:"canLock"`
}

// pairedTVWhere is the SQL condition (on devices d) for a TV that counts
// as the user's own: of their household and paired by them, and for a
// user with a profile only while it is locked to that profile, so they
// never reach another profile's TV. It is 0 or 1, never NULL.
func pairedTVWhere(u users.User) (string, []any) {
	return `(d.kind = 'tv' AND d.paired_by_user_id IS ? AND d.household_id = ?
	         AND (? = 0 OR d.locked_profile_id IS ?))`,
		[]any{u.ID, u.HouseholdID, u.ProfileID, u.ProfileID}
}

// webDevices: GET /web/devices → {devices}. A manager sees every device of
// the household, anyone else their own browser devices and the household's
// TVs they paired themselves.
func (a *API) webDevices(w http.ResponseWriter, r *http.Request) {
	wu := currentUser(r)
	q := `SELECT d.id, d.name, d.kind, d.locked_profile_id, p.name, d.last_seen, u.username
	      FROM devices d LEFT JOIN users u ON u.id = d.user_id
	      LEFT JOIN profiles p ON p.id = d.locked_profile_id `
	var args []any
	if managesHousehold(wu.user) {
		q += `WHERE d.household_id = ? ORDER BY d.id`
		args = []any{wu.user.HouseholdID}
	} else {
		tv, tvArgs := pairedTVWhere(wu.user)
		q += `WHERE (d.user_id = ? AND d.kind = 'browser') OR ` + tv + ` ORDER BY d.id`
		args = append([]any{wu.user.ID}, tvArgs...)
	}
	rows, err := a.rd.QueryContext(r.Context(), q, args...)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []webDeviceJSON{}
	for rows.Next() {
		var d webDeviceJSON
		var locked sql.NullInt64
		var seen int64
		var lockedName, username sql.NullString
		if err := rows.Scan(&d.ID, &d.Name, &d.Kind, &locked, &lockedName, &seen, &username); err != nil {
			a.internal(w, err)
			return
		}
		d.LastSeen = time.Unix(seen, 0).UTC()
		if locked.Valid {
			d.LockedProfileID = &locked.Int64
		}
		if lockedName.Valid {
			d.LockedProfileName = &lockedName.String
		}
		if username.Valid {
			d.Username = &username.String
		}
		d.Current = d.ID == wu.session.DeviceID
		d.CanRemove = true // listed only what the user may remove (or, for a manager, see)
		d.CanLock = managesHousehold(wu.user) && d.Kind == "tv"
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	// A manager cannot remove another manager's or administrator's browser.
	if managesHousehold(wu.user) {
		for i := range out {
			if out[i].Kind == "browser" && !out[i].Current {
				if m, err := a.browserOwnerManages(r, out[i].ID); err != nil {
					a.internal(w, err)
					return
				} else if m {
					out[i].CanRemove = false
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// managesHousehold: whether u may manage their household: with the
// household right, or as a server admin (who has every right).
func managesHousehold(u users.User) bool { return u.CanManage || u.IsAdmin }

// browserOwnerManages: whether the user of browser device id may manage
// their household or is a server administrator.
func (a *API) browserOwnerManages(r *http.Request, id int64) (bool, error) {
	var m bool
	err := a.rd.QueryRowContext(r.Context(),
		`SELECT u.can_manage OR u.is_admin FROM devices d JOIN users u ON u.id = d.user_id WHERE d.id = ?`, id).Scan(&m)
	return m, err
}

// webRemoveDevice: DELETE /web/devices/{id}. Own browser devices (the
// current one signs out) and the TVs the user paired (pairedTVWhere); for a
// manager also every TV of the household and the browser devices of its
// non-managing users. Anything else is 404, another manager's browser 403
// user_is_manager, a server administrator's browser 403 user_is_admin.
func (a *API) webRemoveDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	wu := currentUser(r)
	ctx := r.Context()
	var name, kind string
	var household int64
	var owner sql.NullInt64
	var ownerManages, ownerAdmin sql.NullBool
	var ownTV bool // a TV the user paired (pairedTVWhere)
	tv, tvArgs := pairedTVWhere(wu.user)
	err := a.rd.QueryRowContext(ctx,
		`SELECT d.name, d.kind, d.household_id, d.user_id, u.can_manage, u.is_admin, `+tv+` FROM devices d
		 LEFT JOIN users u ON u.id = d.user_id WHERE d.id = ?`, append(tvArgs, id)...).
		Scan(&name, &kind, &household, &owner, &ownerManages, &ownerAdmin, &ownTV)
	own := owner.Valid && owner.Int64 == wu.user.ID
	switch {
	case errors.Is(err, sql.ErrNoRows),
		err == nil && household != wu.user.HouseholdID,
		err == nil && !managesHousehold(wu.user) && !(kind == "browser" && own) && !ownTV:
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	if kind == "browser" && !own && ownerAdmin.Bool {
		writeError(w, http.StatusForbidden, apierr.CodeUserIsAdmin, "the user is a server administrator; their browsers cannot be removed here")
		return
	}
	if kind == "browser" && !own && ownerManages.Bool {
		writeError(w, http.StatusForbidden, apierr.CodeUserIsManager, "the user may manage the household; only the server admin changes them")
		return
	}
	// Removing a TV or someone else's browser is household management, for
	// a manager also a TV they paired; a user unpairs the TVs they paired
	// without a password.
	if !(kind == "browser" && own) && managesHousehold(wu.user) && !a.sessionConfirmed(r) {
		writeConfirmationRequired(w)
		return
	}
	if kind == "browser" {
		if err := a.deleteBrowserDevice(ctx, id); err != nil {
			a.internal(w, err)
			return
		}
		if id == wu.session.DeviceID {
			a.clearUserCookie(w, r)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := a.auth.RemoveDevice(ctx, id); err != nil {
		a.internal(w, err)
		return
	}
	// No deviceId: the device is gone (and the reference would be cleared).
	a.event(ctx, events.Event{Kind: events.KindDeviceRemoved, Data: map[string]any{"name": name, "byUser": wu.user.Username}})
	a.stopDevicePlays(id, 0)
	w.WriteHeader(http.StatusNoContent)
}

// webLockDevice: PUT /web/devices/{id} {lockedProfileId|null} locks a TV of
// the household to a profile of it, or (null) unlocks it.
func (a *API) webLockDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		LockedProfileID json.RawMessage `json:"lockedProfileId"`
	}
	if !decode(w, r, &b) {
		return
	}
	var v *int64
	if len(b.LockedProfileID) == 0 || json.Unmarshal(b.LockedProfileID, &v) != nil || (v != nil && *v <= 0) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidJSON, "lockedProfileId must be a profile id or null")
		return
	}
	var lock int64
	if v != nil {
		lock = *v
	}
	ctx := r.Context()
	var one int
	err := a.rd.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE id = ? AND kind = 'tv' AND household_id = ?`,
		id, currentUser(r).user.HouseholdID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	switch err := a.auth.LockDevice(ctx, id, lock); {
	case errors.Is(err, auth.ErrUnknownDevice):
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return
	case errors.Is(err, auth.ErrUnknownProfile):
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	if lock != 0 {
		a.stopDevicePlays(id, lock)
	}
	w.WriteHeader(http.StatusNoContent)
}

// onConnectName reports whether r is a secure request (requestOrigin) on
// the Connect hostname.
func (a *API) onConnectName(r *http.Request) bool {
	origin, secure := a.requestOrigin(r)
	u, err := url.Parse(origin)
	return secure && err == nil && hostName(u.Host) == hostName(a.cfg.Connect.Hostname())
}
