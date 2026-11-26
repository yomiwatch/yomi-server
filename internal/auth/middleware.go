package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"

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

// UserCookie is the name of the cookie that holds a user's browser
// session token (yu_...) on the TV origin. The __Host- prefix makes
// browsers refuse it with a Domain or a Path other than /, so another host
// of the same site (a sibling *.yomi.watch server) cannot plant one that
// shadows it.
const UserCookie = "__Host-yomi_user"

// UserCookieValue returns the value of the request's user cookie; false
// when there is none, it is empty, or there is more than one (a planted
// cookie next to the real one: neither is trusted).
func UserCookieValue(r *http.Request) (string, bool) {
	var v string
	n := 0
	for _, c := range r.Cookies() {
		if c.Name == UserCookie {
			v = c.Value
			n++
		}
	}
	return v, n == 1 && v != ""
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

// RequireDevice only lets through requests with a valid device token, or
// without any bearer token a valid user cookie (see SetCookieLookup), and
// puts the device in the context. A bearer token always wins over the
// cookie. Against CSRF, a cookie request with a method other than GET or
// HEAD must have Content-Type: application/json (415 json_required): a
// form on another site cannot send that without a preflight.
func (s *Service) RequireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearer(r)
		if !ok {
			s.requireCookieDevice(w, r, next)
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
	tok, ok := UserCookieValue(r)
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
// puts device and profile in the context. The user cookie does not count
// here: a browser selects a profile with it (RequireDevice) and then sends
// that session token, like a TV.
func (s *Service) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearer(r)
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
	s.TouchDevice(d.ID, devSeen)
	if now := s.now().Unix(); now-sessSeen >= int64(lastSeenEvery.Seconds()) {
		s.touch.Touch(fmt.Sprint("session:", sid), `UPDATE session_tokens SET last_seen = ? WHERE id = ?`, now, sid)
	}
	return d, p, nil
}

// TouchDevice updates a device's last_seen (seen: the stored value) at
// most once a minute, in the background: the request does not wait for
// the writer, and an error here must not make it fail.
func (s *Service) TouchDevice(id, seen int64) {
	if now := s.now().Unix(); now-seen >= int64(lastSeenEvery.Seconds()) {
		s.touch.Touch(fmt.Sprint("device:", id), `UPDATE devices SET last_seen = ? WHERE id = ?`, now, id)
	}
}

func bearer(r *http.Request) (string, bool) {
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
	apierr.Write(w, http.StatusInternalServerError, apierr.CodeInternal, "internal error")
}

func unauthorized(w http.ResponseWriter) {
	apierr.Write(w, http.StatusUnauthorized, apierr.CodeUnauthorized, "not signed in or invalid token")
}
