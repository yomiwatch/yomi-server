package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// Device is the authenticated device.
type Device struct {
	ID          int64
	Name        string
	HouseholdID int64
	// LockedProfileID is the only profile this device may use; 0: none.
	LockedProfileID int64
	// UserID is the user a browser device belongs to; 0: none (a TV).
	UserID int64
	// Kind is "tv" or "browser".
	Kind string
}

// Profile is the profile chosen for a session.
type Profile struct {
	ID    int64
	Name  string
	Color string
}

// Identity is the result of AuthenticateToken. ProfileID is 0 for a device
// token.
type Identity struct {
	DeviceID  int64
	ProfileID int64
}

type ctxKey int

const (
	deviceKey ctxKey = iota
	profileKey
)

// DeviceFromContext returns the device set by RequireDevice/RequireSession.
func DeviceFromContext(ctx context.Context) (Device, bool) {
	d, ok := ctx.Value(deviceKey).(Device)
	return d, ok
}

// ProfileFromContext returns the profile set by RequireSession.
func ProfileFromContext(ctx context.Context) (Profile, bool) {
	p, ok := ctx.Value(profileKey).(Profile)
	return p, ok
}

// AuthenticateToken checks a device (yd_) or session token (ys_). Only a
// session token yields a ProfileID. A session token unused for sessionIdle
// is invalid.
func (s *Service) AuthenticateToken(ctx context.Context, raw string) (Identity, error) {
	switch {
	case strings.HasPrefix(raw, devicePrefix):
		d, err := s.lookupDevice(ctx, raw)
		if err != nil {
			return Identity{}, err
		}
		return Identity{DeviceID: d.ID}, nil
	case strings.HasPrefix(raw, sessionPrefix):
		d, p, err := s.lookupSession(ctx, raw)
		if err != nil {
			return Identity{}, err
		}
		return Identity{DeviceID: d.ID, ProfileID: p.ID}, nil
	}
	return Identity{}, ErrInvalidToken
}

// The user cookie holds a user's browser session token (yu_...). Its
// name depends on the request's origin: SecureUserCookie on a secure
// (https) origin, PlainUserCookie on plain http (the home network on
// http://<ip>), where a browser refuses a Secure cookie. A request only
// counts the name of its own origin.
const (
	// SecureUserCookie (HttpOnly; Secure; SameSite=Strict; Path=/): the
	// __Host- prefix makes browsers refuse it with a Domain or a Path other
	// than /, so another host of the same site (a sibling *.yomi.direct
	// server) cannot plant one that shadows it.
	SecureUserCookie = "__Host-yomi_user"
	// PlainUserCookie (HttpOnly; SameSite=Strict; Path=/, no Secure).
	PlainUserCookie = "yomi_user"
)

// UserCookieValue returns the value of the request's user cookie called
// name; false when there is none, it is empty, or there is more than one
// (a planted cookie next to the real one: neither is trusted).
func UserCookieValue(r *http.Request, name string) (string, bool) {
	var v string
	n := 0
	for _, c := range r.Cookies() {
		if c.Name == name {
			v = c.Value
			n++
		}
	}
	return v, n == 1 && v != ""
}

// SetCookieName makes RequireDevice read the user cookie with the name f
// gives for the request (SecureUserCookie or PlainUserCookie). Without it
// the name is SecureUserCookie. Call it before serving.
func (s *Service) SetCookieName(f func(*http.Request) string) {
	s.cookieName = f
}

// IsJSON reports whether the request has Content-Type: application/json.
// Both CSRF guards (the admin API and cookie requests on the TV API) use it.
func IsJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// SetCookieLookup makes RequireDevice accept the user cookie when a
// request has no bearer token: f returns the browser device of the
// cookie's session, or ErrInvalidToken. Call it before serving.
func (s *Service) SetCookieLookup(f func(ctx context.Context, token string) (Device, error)) {
	s.cookieLookup = f
}

// SetUserBearerLookup makes RequireDevice accept a user session token
// (accounts.UserTokenPrefix) as bearer, the iOS app's: f returns the
// device of that session, or ErrInvalidToken. Each kind of token works
// through its own transport only, so f and the cookie lookup refuse each
// other's sessions. Call it before serving.
func (s *Service) SetUserBearerLookup(f func(ctx context.Context, token string) (Device, error)) {
	s.userBearerLookup = f
}

// RequireDevice only lets through requests with a valid device token, a
// valid app session token as bearer (the iOS app, see
// SetUserBearerLookup), or without any bearer token a valid user
// cookie, and puts the device in the context. A bearer token always wins
// over the cookie. Against CSRF, a cookie request with a method other
// than GET or HEAD must have Content-Type: application/json (415
// json_required): a form on another site cannot send that without a
// preflight. A bearer request needs no such guard: no other site can make
// a browser send it.
func (s *Service) RequireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := Bearer(r)
		if !ok {
			s.requireCookieDevice(w, r, next)
			return
		}
		if strings.HasPrefix(raw, accounts.UserTokenPrefix) {
			if s.userBearerLookup == nil {
				unauthorized(w)
				return
			}
			d, err := s.userBearerLookup(r.Context(), raw)
			if err != nil {
				fail(w, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceKey, d)))
			return
		}
		if !strings.HasPrefix(raw, devicePrefix) {
			unauthorized(w)
			return
		}
		d, err := s.lookupDevice(r.Context(), raw)
		if err != nil {
			fail(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceKey, d)))
	})
}

func (s *Service) requireCookieDevice(w http.ResponseWriter, r *http.Request, next http.Handler) {
	name := SecureUserCookie
	if s.cookieName != nil {
		name = s.cookieName(r)
	}
	tok, ok := UserCookieValue(r, name)
	if !ok || s.cookieLookup == nil {
		unauthorized(w)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !IsJSON(r) {
		apierr.Write(w, http.StatusUnsupportedMediaType, apierr.CodeJSONRequired, "request must have Content-Type: application/json")
		return
	}
	d, err := s.cookieLookup(r.Context(), tok)
	if err != nil {
		fail(w, err)
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceKey, d)))
}

// RequireSession only lets through requests with a valid session token and
// puts device and profile in the context. A browser's session token also
// needs the browser's user session (see checkBrowser). The user cookie
// does not count here: a browser selects a profile with it (RequireDevice)
// and then sends that session token, like a TV.
func (s *Service) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := Bearer(r)
		if !ok || !strings.HasPrefix(raw, sessionPrefix) {
			unauthorized(w)
			return
		}
		d, p, err := s.lookupSession(r.Context(), raw)
		if err != nil {
			fail(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), deviceKey, d)
		ctx = context.WithValue(ctx, profileKey, p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Service) lookupDevice(ctx context.Context, raw string) (Device, error) {
	var d Device
	var seen int64
	err := s.rd.QueryRowContext(ctx,
		`SELECT id, name, household_id, kind, COALESCE(locked_profile_id, 0), COALESCE(user_id, 0), last_seen
		 FROM devices WHERE token_hash = ?`, hashToken(raw)).
		Scan(&d.ID, &d.Name, &d.HouseholdID, &d.Kind, &d.LockedProfileID, &d.UserID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrInvalidToken
	}
	if err != nil {
		return Device{}, fmt.Errorf("look up device: %w", err)
	}
	if d.Kind == "tv" && seen <= s.now().Add(-tvIdle).Unix() {
		return Device{}, ErrInvalidToken
	}
	s.TouchDevice(d.ID, seen)
	return d, nil
}

func (s *Service) lookupSession(ctx context.Context, raw string) (Device, Profile, error) {
	var d Device
	var p Profile
	var sid, devSeen, sessSeen int64
	err := s.rd.QueryRowContext(ctx,
		`SELECT st.id, st.last_seen, d.id, d.name, d.household_id, d.kind, COALESCE(d.locked_profile_id, 0), COALESCE(d.user_id, 0), d.last_seen, p.id, p.name, p.color
		 FROM session_tokens st
		 JOIN devices d ON d.id = st.device_id
		 JOIN profiles p ON p.id = st.profile_id
		 WHERE st.token_hash = ? AND p.household_id = d.household_id AND st.last_seen > ?
		   AND (d.locked_profile_id IS NULL OR d.locked_profile_id = p.id)`,
		hashToken(raw), s.now().Add(-sessionIdle).Unix()).
		Scan(&sid, &sessSeen, &d.ID, &d.Name, &d.HouseholdID, &d.Kind, &d.LockedProfileID, &d.UserID, &devSeen, &p.ID, &p.Name, &p.Color)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, Profile{}, ErrInvalidToken
	}
	if err != nil {
		return Device{}, Profile{}, fmt.Errorf("look up session: %w", err)
	}
	if d.Kind == "browser" {
		if err := s.checkBrowser(ctx, d); err != nil {
			return Device{}, Profile{}, err
		}
	}
	s.TouchDevice(d.ID, devSeen)
	if now := s.now().Unix(); now-sessSeen >= int64(lastSeenEvery.Seconds()) {
		s.touch.Touch(fmt.Sprint("session:", sid), `UPDATE session_tokens SET last_seen = ? WHERE id = ?`, now, sid)
	}
	return d, p, nil
}

// SetBrowserEnd sets how a browser device is removed when its user
// session is gone or its user's binding no longer matches it (see
// checkBrowser): f deletes the device and stops its playbacks. nil (the
// default) only deletes the row. Call it before serving.
func (s *Service) SetBrowserEnd(f func(ctx context.Context, deviceID int64) error) {
	s.browserEnd = f
}

// checkBrowser lets a profile session of browser device d through only
// while the device has a live user session and the user's binding (household
// and profile) is the device's; it refreshes that user session, so a
// browser that only uses its profile session stays signed in. Otherwise
// the device is removed and the token refused.
func (s *Service) checkBrowser(ctx context.Context, d Device) error {
	now := s.now()
	var id, seen int64
	err := s.rd.QueryRowContext(ctx,
		`SELECT us.id, us.last_seen_at
		 FROM (SELECT id, user_id, last_seen_at FROM user_sessions
		       WHERE device_id = ? AND NOT `+accounts.SessionExpiredSQL+`) us
		 JOIN users u ON u.id = us.user_id
		 WHERE u.id = ? AND u.household_id = ? AND COALESCE(u.profile_id, 0) = ?`,
		d.ID, now.Unix(), now.Unix(), now.Unix(), d.UserID, d.HouseholdID, d.LockedProfileID).Scan(&id, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		if err := s.endBrowser(ctx, d.ID); err != nil {
			return fmt.Errorf("remove browser device: %w", err)
		}
		return ErrInvalidToken
	}
	if err != nil {
		return fmt.Errorf("look up user session: %w", err)
	}
	if accounts.SessionNeedsTouch(time.Unix(seen, 0), now) {
		s.touch.Touch(fmt.Sprint("user-session:", id),
			`UPDATE user_sessions SET last_seen_at = ? WHERE id = ?`, now.Unix(), id)
	}
	return nil
}

func (s *Service) endBrowser(ctx context.Context, id int64) error {
	if s.browserEnd != nil {
		return s.browserEnd(ctx, id)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND kind = 'browser'`, id)
	return err
}

// TouchDevice updates a device's last_seen (seen: the stored value) at
// most once a minute, in the background: the request does not wait for
// the writer, and an error here must not make it fail.
func (s *Service) TouchDevice(id, seen int64) {
	if now := s.now().Unix(); now-seen >= int64(lastSeenEvery.Seconds()) {
		s.touch.Touch(fmt.Sprint("device:", id), `UPDATE devices SET last_seen = ? WHERE id = ?`, now, id)
	}
}

// Bearer returns the request's bearer token (Authorization: Bearer ...);
// false without one.
func Bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) <= len(p) || !strings.EqualFold(h[:len(p)], p) {
		return "", false
	}
	return strings.TrimSpace(h[len(p):]), true
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrInvalidToken) {
		unauthorized(w)
		return
	}
	if errors.Is(err, ErrPasswordChangeRequired) {
		apierr.Write(w, http.StatusForbidden, apierr.CodePasswordChangeRequired, "change your temporary password first")
		return
	}
	apierr.Write(w, http.StatusInternalServerError, apierr.CodeInternal, "internal error")
}

func unauthorized(w http.ResponseWriter) {
	apierr.Write(w, http.StatusUnauthorized, apierr.CodeUnauthorized, "not signed in or invalid token")
}
