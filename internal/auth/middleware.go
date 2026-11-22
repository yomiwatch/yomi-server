package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Device is het geauthenticeerde apparaat.
type Device struct {
	ID   int64
	Name string
}

// Profile is het gekozen profiel van een sessie.
type Profile struct {
	ID      int64
	Name    string
	Color   string
	IsAdmin bool
}

// Identity is het resultaat van AuthenticateToken. ProfileID is 0 voor een
// apparaattoken.
type Identity struct {
	DeviceID  int64
	ProfileID int64
}

type ctxKey int

const (
	deviceKey ctxKey = iota
	profileKey
)

// DeviceFromContext geeft het apparaat dat RequireDevice/RequireSession zette.
func DeviceFromContext(ctx context.Context) (Device, bool) {
	d, ok := ctx.Value(deviceKey).(Device)
	return d, ok
}

// ProfileFromContext geeft het profiel dat RequireSession zette.
func ProfileFromContext(ctx context.Context) (Profile, bool) {
	p, ok := ctx.Value(profileKey).(Profile)
	return p, ok
}

// AuthenticateToken controleert een apparaat- (yd_) of sessietoken (ys_),
// bijvoorbeeld uit de URL van HLS-segmenten. Alleen een sessietoken levert
// een ProfileID op.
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

// RequireDevice laat alleen verzoeken met een geldig apparaattoken door en
// zet het apparaat in de context.
func (s *Service) RequireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearer(r)
		if !ok || !strings.HasPrefix(raw, devicePrefix) {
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

// RequireSession laat alleen verzoeken met een geldig sessietoken door en
// zet apparaat en profiel in de context.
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
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, last_seen FROM devices WHERE token_hash = ?`, hashToken(raw)).
		Scan(&d.ID, &d.Name, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrInvalidToken
	}
	if err != nil {
		return Device{}, fmt.Errorf("apparaat opzoeken: %w", err)
	}
	s.touchDevice(ctx, d.ID, seen)
	return d, nil
}

func (s *Service) lookupSession(ctx context.Context, raw string) (Device, Profile, error) {
	var d Device
	var p Profile
	var sid, devSeen, sessSeen int64
	err := s.db.QueryRowContext(ctx,
		`SELECT st.id, st.last_seen, d.id, d.name, d.last_seen, p.id, p.name, p.color, p.is_admin
		 FROM session_tokens st
		 JOIN devices d ON d.id = st.device_id
		 JOIN profiles p ON p.id = st.profile_id
		 WHERE st.token_hash = ?`, hashToken(raw)).
		Scan(&sid, &sessSeen, &d.ID, &d.Name, &devSeen, &p.ID, &p.Name, &p.Color, &p.IsAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, Profile{}, ErrInvalidToken
	}
	if err != nil {
		return Device{}, Profile{}, fmt.Errorf("sessie opzoeken: %w", err)
	}
	s.touchDevice(ctx, d.ID, devSeen)
	if now := s.now().Unix(); now-sessSeen >= int64(lastSeenEvery.Seconds()) {
		s.db.ExecContext(ctx, `UPDATE session_tokens SET last_seen = ? WHERE id = ?`, now, sid)
	}
	return d, p, nil
}

// touchDevice werkt last_seen hooguit eens per minuut bij. Een fout hierbij
// mag een verzoek niet laten mislukken.
func (s *Service) touchDevice(ctx context.Context, id, seen int64) {
	if now := s.now().Unix(); now-seen >= int64(lastSeenEvery.Seconds()) {
		s.db.ExecContext(ctx, `UPDATE devices SET last_seen = ? WHERE id = ?`, now, id)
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
	writeError(w, http.StatusInternalServerError, "interne fout")
}

func unauthorized(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, "niet aangemeld of ongeldig token")
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"fout": msg})
}
