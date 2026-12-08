package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// Users sign in on the TV origin (/api/v1/web/...) with the user cookie:
// on a secure origin __Host-yomi_user (HttpOnly, Secure, SameSite=Strict,
// Path=/, no Domain), on plain http yomi_user (the same without Secure,
// which a browser refuses there); see userCookieName. A request only
// counts the name of its own origin, and with more than one of them it
// counts as signed out. Its value is the user session token; it never
// appears in a response body of a browser sign-in.
//
// The iOS app signs in with "client": "ios" (and a "deviceName"): it gets
// an app session (users.AppSession, AppIdleTTL from its last use), its
// token in the body and no cookie, and sends that token as
// "Authorization: Bearer yu_..." (requestUser, and RequireDevice), which
// wins over a cookie. The admin API never takes it: requireAdmin only
// counts the cookie (cookieUser). Every session
// has its own browser device (kind 'browser', locked to the user's profile
// when the user has one), which RequireDevice finds through the cookie;
// with it the browser selects a profile and then uses that session token
// like a TV. Signing out deletes the session and the device.

const (
	webLimit = 5 // login, accept and password-link attempts per IP per minute
	// tokenLookupLimit: GET of an invitation or password link per IP per
	// minute (kinds "invitation-view" and "password-view").
	tokenLookupLimit = 30
)

// webUser is the signed-in user of a request (requireUser).
type webUser struct {
	user    users.User
	session users.Session
	token   string
}

type webUserKey struct{}

// currentUser returns the user set by requireUser.
func currentUser(r *http.Request) webUser {
	u, _ := r.Context().Value(webUserKey{}).(webUser)
	return u
}

// requireUser lets a request through only with a valid user session
// token, as bearer or in the cookie (see requestUser; otherwise 401
// user_unauthorized), and puts the user in the context.
// While the user must still change a temporary password it answers 403
// password_change_required (see requireUserDuringChange).
func (a *API) requireUser(next http.HandlerFunc) http.Handler {
	return a.userGate(false, next)
}

// requireUserDuringChange is requireUser that also lets a user through
// who must still change the password: for GET /web/me and
// PUT /web/me/password.
func (a *API) requireUserDuringChange(next http.HandlerFunc) http.Handler {
	return a.userGate(true, next)
}

func (a *API) userGate(duringChange bool, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wu, ok, err := a.requestUser(r)
		if err != nil {
			a.internal(w, err)
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, apierr.CodeUserUnauthorized, "not signed in")
			return
		}
		if wu.user.MustChangePassword && !duringChange {
			writePasswordChangeRequired(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), webUserKey{}, wu)))
	})
}

func writePasswordChangeRequired(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, apierr.CodePasswordChangeRequired, "change your temporary password first")
}

// requestUser returns the user of the request: of its bearer token when
// it has one (only an app session's yu_ token counts, and an invalid one
// does not fall back to the cookie), otherwise of its cookie; false
// without a valid one.
func (a *API) requestUser(r *http.Request) (webUser, bool, error) {
	if tok, ok := auth.Bearer(r); ok {
		if !strings.HasPrefix(tok, accounts.UserTokenPrefix) {
			return webUser{}, false, nil
		}
		return a.tokenUser(r.Context(), tok, true)
	}
	return a.cookieUser(r)
}

// cookieUser returns the user of the request's cookie; false without a
// valid one, and for an app session's token (that is a bearer token
// only). It never looks at a bearer token: the admin API (requireAdmin,
// session) only takes the cookie, so never an app session.
func (a *API) cookieUser(r *http.Request) (webUser, bool, error) {
	tok, ok := auth.UserCookieValue(r, a.userCookieName(r))
	if !ok {
		return webUser{}, false, nil
	}
	return a.tokenUser(r.Context(), tok, false)
}

// tokenUser returns the user of user session token tok; false for an
// unknown or expired one, and for one of the other transport: app is
// true for a bearer token, which must be an app session's, false for the
// cookie, which must be a browser session's.
func (a *API) tokenUser(ctx context.Context, tok string, app bool) (webUser, bool, error) {
	u, se, err := a.users.SessionUser(ctx, tok)
	if errors.Is(err, users.ErrNoSession) {
		return webUser{}, false, nil
	}
	if err != nil {
		return webUser{}, false, err
	}
	if se.App != app {
		return webUser{}, false, nil
	}
	return webUser{user: u, session: se, token: tok}, true, nil
}

// cookieDevice is the auth cookie lookup: the browser device of the
// browser session of token (an app session's token is refused, see
// appDevice). Household and lock come from the user's current
// binding, never only from the device row: a device that disagrees (its
// row was changed, or the binding changed while it was being made) is
// removed and the cookie refused. While the user must still change a
// temporary password the cookie is refused with
// auth.ErrPasswordChangeRequired (403 password_change_required).
func (a *API) cookieDevice(ctx context.Context, token string) (auth.Device, error) {
	return a.userDevice(ctx, token, false)
}

// appDevice is the auth user bearer lookup: cookieDevice for an app
// session's token sent as bearer (a browser session's is refused).
func (a *API) appDevice(ctx context.Context, token string) (auth.Device, error) {
	return a.userDevice(ctx, token, true)
}

func (a *API) userDevice(ctx context.Context, token string, app bool) (auth.Device, error) {
	u, se, err := a.users.SessionUser(ctx, token)
	if errors.Is(err, users.ErrNoSession) {
		return auth.Device{}, auth.ErrInvalidToken
	}
	if err == nil && se.App != app {
		return auth.Device{}, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Device{}, err
	}
	if u.MustChangePassword {
		return auth.Device{}, auth.ErrPasswordChangeRequired
	}
	d := auth.Device{UserID: u.ID}
	var seen int64
	err = a.rd.QueryRowContext(ctx,
		`SELECT id, name, household_id, kind, COALESCE(locked_profile_id, 0), last_seen FROM devices
		 WHERE id = ? AND user_id = ? AND kind = 'browser'`, se.DeviceID, u.ID).
		Scan(&d.ID, &d.Name, &d.HouseholdID, &d.Kind, &d.LockedProfileID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Device{}, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Device{}, err
	}
	if d.HouseholdID != u.HouseholdID || d.LockedProfileID != u.ProfileID {
		if err := a.deleteBrowserDevice(ctx, d.ID); err != nil {
			return auth.Device{}, err
		}
		return auth.Device{}, auth.ErrInvalidToken
	}
	a.auth.TouchDevice(d.ID, seen)
	return d, nil
}

// startUserSession signs u in: a new browser device and session of kind,
// and returns the session token. For the web kinds it sets the cookie
// (WebStaySignedIn for StaySignedInTTL, otherwise a browser-session
// cookie); for AppSession it sets none (the caller answers the token) and
// names the device deviceName. A session the request already had (bearer
// or cookie) is ended first, so a browser or app never keeps two.
func (a *API) startUserSession(w http.ResponseWriter, r *http.Request, u users.User, kind users.SessionKind, deviceName string) (string, error) {
	ctx := r.Context()
	// An app sign-in from a request that carries a browser cookie also ends
	// that browser session: acceptable, as the cookie only comes with a
	// browser, and a browser or app never keeps two sessions anyway.
	if err := a.endUserSession(r); err != nil {
		return "", err
	}
	ua := truncateUTF8(r.UserAgent(), maxUserAgentLen)
	name := ua
	if kind == users.AppSession {
		name = deviceName
	}
	if name == "" {
		name = "Browser"
	}
	// A browser device has no device token: an unusable placeholder keeps
	// token_hash unique (a real one is hex, never with this prefix).
	placeholder, err := accounts.NewToken()
	if err != nil {
		return "", err
	}
	var locked any // NULL: the whole household
	if u.ProfileID != 0 {
		locked = u.ProfileID
	}
	res, err := a.db.ExecContext(ctx,
		`INSERT INTO devices(name, token_hash, household_id, kind, locked_profile_id, user_id, created_at, last_seen)
		 VALUES(?, ?, ?, 'browser', ?, ?, ?, ?)`,
		name, "browser:"+placeholder, u.HouseholdID, locked, u.ID, a.now().Unix(), a.now().Unix())
	if err != nil {
		return "", err
	}
	dev, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	tok, err := a.users.NewSession(ctx, u.ID, dev, ua, kind)
	if err != nil {
		a.deleteBrowserDevice(ctx, dev)
		return "", err
	}
	// NewSession deleted the expired sessions; their browser devices (and
	// the profile sessions on them) go too. Only older ones: a device of a
	// sign-in happening right now has no session yet.
	if err := a.removeOrphanBrowsers(ctx); err != nil {
		a.log.Warn("removing browser devices without a session failed", "err", err)
	}
	if kind == users.AppSession {
		return tok, nil
	}
	_, secure := a.requestOrigin(r)
	c := &http.Cookie{Name: a.userCookieName(r), Value: tok, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode}
	if kind == users.WebStaySignedIn {
		c.MaxAge = int(users.StaySignedInTTL.Seconds())
		c.Expires = a.now().Add(users.StaySignedInTTL)
	}
	http.SetCookie(w, c)
	return tok, nil
}

// removeOrphanBrowsers deletes the browser devices (over a minute old)
// whose user session is gone, stopping their playbacks.
func (a *API) removeOrphanBrowsers(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx,
		`SELECT id FROM devices WHERE kind = 'browser' AND created_at < ?
		   AND NOT EXISTS (SELECT 1 FROM user_sessions s WHERE s.device_id = devices.id)`,
		a.now().Add(-time.Minute).Unix())
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close() // before the deletes: the writer is a single connection
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := a.deleteBrowserDevice(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// endUserSession ends the session of the request (its bearer token or
// cookie, see requestUser), if valid, with its browser device.
func (a *API) endUserSession(r *http.Request) error {
	wu, ok, err := a.requestUser(r)
	if err != nil || !ok {
		return err
	}
	if err := a.users.RevokeToken(r.Context(), wu.token); err != nil {
		return err
	}
	return a.deleteBrowserDevice(r.Context(), wu.session.DeviceID)
}

// deleteBrowserDevice removes a browser device (its profile sessions go
// with it) and stops its playbacks.
func (a *API) deleteBrowserDevice(ctx context.Context, id int64) error {
	if _, err := a.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND kind = 'browser'`, id); err != nil {
		return err
	}
	a.stopDevicePlays(id, 0)
	return nil
}

// clearUserCookie removes the user cookie of r's origin.
func (a *API) clearUserCookie(w http.ResponseWriter, r *http.Request) {
	_, secure := a.requestOrigin(r)
	http.SetCookie(w, &http.Cookie{Name: a.userCookieName(r), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

// webLimitKey is the key of the client's attempts of kind in webLimit.
func (a *API) webLimitKey(r *http.Request, kind string) string {
	return kind + ":" + clientKey(a.tvClientIP(r))
}

// webLimited is webLimitedN with webLimit.
func (a *API) webLimited(w http.ResponseWriter, r *http.Request, kind string) bool {
	return a.webLimitedN(w, r, kind, webLimit)
}

// webLimitedN counts an attempt of kind from the client and answers 429
// rate_limited (returning true) when it is over n in a minute.
func (a *API) webLimitedN(w http.ResponseWriter, r *http.Request, kind string, n int) bool {
	if a.webLimit.hit(a.webLimitKey(r, kind), n, a.now()) {
		return false
	}
	writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many attempts, try again in a minute")
	return true
}

// signInClient is the part of a sign-in body (login, accepting an
// invitation, a password link) that says who signs in: "client": "ios"
// is the iOS app (an app session, the token in the answer); anything
// else is a browser.
type signInClient struct {
	Client     string `json:"client"`
	DeviceName string `json:"deviceName"`
}

func (c signInClient) app() bool { return c.Client == "ios" }

// signIn starts u's session for the client (a web session of webKind for
// a browser) and answers code with the user, and for the app the token.
func (a *API) signIn(w http.ResponseWriter, r *http.Request, code int, u users.User, c signInClient, webKind users.SessionKind) {
	kind, name := webKind, ""
	if c.app() {
		kind, name = users.AppSession, truncateUTF8(strings.TrimSpace(c.DeviceName), maxUserAgentLen)
		if name == "" {
			name = "iPhone"
		}
	}
	tok, err := a.startUserSession(w, r, u, kind, name)
	if err != nil {
		a.internal(w, err)
		return
	}
	out := map[string]any{"user": a.toUserJSON(u)}
	if kind == users.AppSession {
		out["token"] = tok
	}
	writeJSON(w, code, out)
}

// webAccountError answers the username and password errors of the web
// routes; anything else is an internal error.
func (a *API) webAccountError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, accounts.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidUsername, "a username has 2 to 32 characters: a-z, 0-9, dot, dash or underscore")
	case errors.Is(err, accounts.ErrPasswordTooShort):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordTooShort, "a password must have at least 10 characters")
	case errors.Is(err, accounts.ErrPasswordTooLong):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordTooLong, "a password can have at most 1024 bytes")
	case errors.Is(err, users.ErrPasswordUnchanged):
		writeError(w, http.StatusBadRequest, apierr.CodePasswordUnchanged, "choose a password that differs from the current one")
	case errors.Is(err, users.ErrUsernameTaken):
		writeError(w, http.StatusConflict, apierr.CodeUsernameTaken, "this username is already taken")
	case errors.Is(err, users.ErrInvitationInvalid):
		writeError(w, http.StatusGone, apierr.CodeInvitationInvalid, "this invitation is no longer valid")
	case errors.Is(err, users.ErrPasswordLinkInvalid):
		writeError(w, http.StatusGone, apierr.CodePasswordLinkInvalid, "this password link is no longer valid")
	default:
		a.internal(w, err)
	}
}

// webLogin: POST /web/login {username, password, staySignedIn, client,
// deviceName} (see signInClient). An unknown username and a wrong
// password give the same answer.
func (a *API) webLogin(w http.ResponseWriter, r *http.Request) {
	if a.webLimited(w, r, "login") {
		return
	}
	var body struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		StaySignedIn bool   `json:"staySignedIn"`
		signInClient
	}
	if !decode(w, r, &body) {
		return
	}
	u, err := a.users.AuthenticateFrom(r.Context(), clientKey(a.tvClientIP(r)), body.Username, body.Password)
	switch {
	case errors.Is(err, users.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, apierr.CodeInvalidCredentials, "incorrect username or password")
		return
	case errors.Is(err, users.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many failed sign-ins for this account, try again later")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	// A sign-in that worked gives its slot back, so several people behind
	// one address can sign in; failed ones keep counting.
	a.webLimit.refund(a.webLimitKey(r, "login"), a.now())
	kind := users.WebSession
	if body.StaySignedIn {
		kind = users.WebStaySignedIn
	}
	a.signIn(w, r, http.StatusOK, u, body.signInClient, kind)
}

// webLogout: POST /web/logout ends the request's session (bearer or
// cookie) and its browser device; without a valid one there is nothing to
// end (also 204).
func (a *API) webLogout(w http.ResponseWriter, r *http.Request) {
	if err := a.endUserSession(r); err != nil {
		a.internal(w, err)
		return
	}
	a.clearUserCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// webMe: GET /web/me → {user, household: {id, name}, profile|null}.
func (a *API) webMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r).user
	ctx := r.Context()
	profile, err := a.profileOf(ctx, u.HouseholdID, u.ProfileID)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":      a.toUserJSON(u),
		"household": map[string]any{"id": u.HouseholdID, "name": a.householdNameOf(ctx, u.HouseholdID)},
		"profile":   profile,
	})
}

// profileOf returns profile id of a household as the TV sees it; nil for
// id 0 or a profile that is gone.
func (a *API) profileOf(ctx context.Context, householdID, id int64) (*profileJSON, error) {
	if id == 0 {
		return nil, nil
	}
	ps, err := a.profiles(ctx, householdID, id)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// webInvitation: GET /web/invitations/{token} → what the invitation page
// shows before the account is made.
func (a *API) webInvitation(w http.ResponseWriter, r *http.Request) {
	if a.webLimitedN(w, r, "invitation-view", tokenLookupLimit) {
		return
	}
	ctx := r.Context()
	inv, err := a.users.InvitationByToken(ctx, r.PathValue("token"))
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	var household any // null for a new household
	if inv.HouseholdID != 0 {
		household = map[string]string{"name": a.householdNameOf(ctx, inv.HouseholdID)}
	}
	profile, err := a.profileOf(ctx, inv.HouseholdID, inv.ProfileID)
	if err != nil {
		a.internal(w, err)
		return
	}
	var by sql.NullString
	if err := a.rd.QueryRowContext(ctx,
		`SELECT u.username FROM invitations i
		 LEFT JOIN users u ON u.id = i.created_by_user
		 WHERE i.id = ?`, inv.ID).Scan(&by); err != nil {
		a.internal(w, err)
		return
	}
	var invitedBy *string
	if by.Valid {
		invitedBy = &by.String
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"label":            inv.Label,
		"serverName":       a.ServerName(ctx),
		"household":        household,
		"newHouseholdName": inv.NewHouseholdName,
		"profile":          profile,
		"invitedBy":        invitedBy,
		"expiresAt":        inv.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// webAcceptInvitation: POST /web/invitations/{token}/accept {username,
// password, client, deviceName} makes the account and signs it in (a
// browser-session cookie, or for the app the token).
func (a *API) webAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if a.webLimited(w, r, "accept") {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		signInClient
	}
	if !decode(w, r, &body) {
		return
	}
	u, err := a.users.AcceptInvitation(r.Context(), r.PathValue("token"), body.Username, body.Password)
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	a.userAdded(r.Context(), u)
	a.signIn(w, r, http.StatusCreated, u, body.signInClient, users.WebSession)
}

// webPasswordLink: GET /web/password-links/{token} → {username}.
func (a *API) webPasswordLink(w http.ResponseWriter, r *http.Request) {
	if a.webLimitedN(w, r, "password-view", tokenLookupLimit) {
		return
	}
	u, err := a.users.PasswordLinkUser(r.Context(), r.PathValue("token"))
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username})
}

// webUsePasswordLink: POST /web/password-links/{token} {password, client,
// deviceName} sets the password, ends all the user's sessions and signs in
// anew.
func (a *API) webUsePasswordLink(w http.ResponseWriter, r *http.Request) {
	if a.webLimited(w, r, "password") {
		return
	}
	var body struct {
		Password string `json:"password"`
		signInClient
	}
	if !decode(w, r, &body) {
		return
	}
	u, err := a.users.UsePasswordLink(r.Context(), r.PathValue("token"), body.Password)
	if err != nil {
		a.webAccountError(w, err)
		return
	}
	a.stopDisallowedPlays(r.Context()) // of the browser devices that ended
	a.signIn(w, r, http.StatusOK, u, body.signInClient, users.WebSession)
}
