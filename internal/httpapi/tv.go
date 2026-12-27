package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/compat"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/play"
)

const (
	requestLimit      = 5 // POST /devices/request per client (clientKey) per minute
	defaultDeviceName = "Tv"
	defaultServerName = "Yomi"
	maxCapEntries     = 32
)

// apiHandler serves the TV and web API under /api/, with CORS and
// Private Network Access; Handler puts the gates in front of it.
func (a *API) apiHandler() http.Handler {
	mux := http.NewServeMux()
	dev := func(h http.HandlerFunc) http.Handler { return a.auth.RequireDevice(h) }
	ses := func(h http.HandlerFunc) http.Handler { return a.auth.RequireSession(h) }

	mux.HandleFunc("POST /api/v1/devices/request", a.deviceRequest)
	mux.HandleFunc("POST /api/v1/devices/exchange", a.deviceExchange)
	mux.Handle("GET /api/v1/server", dev(a.serverInfo))
	mux.Handle("POST /api/v1/profiles/{id}/select", dev(a.selectProfile))
	mux.Handle("PUT /api/v1/capabilities", dev(a.putCapabilities))
	mux.HandleFunc("GET "+protocol.ProofPath, a.connectProof)

	// Users on the web (see web_auth.go): open, JSON only, per-IP limits.
	web := requireJSONForChanges
	user := func(h http.HandlerFunc) http.Handler { return web(a.requireUser(h)) }
	// Also while a temporary password must still be changed: only these,
	// sign-out and GET /web/server (no cookie needed).
	changing := func(h http.HandlerFunc) http.Handler { return web(a.requireUserDuringChange(h)) }
	mux.Handle("POST /api/v1/web/login", web(http.HandlerFunc(a.webLogin)))
	mux.Handle("POST /api/v1/web/logout", web(http.HandlerFunc(a.webLogout)))
	mux.Handle("GET /api/v1/web/me", changing(a.webMe))
	mux.Handle("GET /api/v1/web/server", web(http.HandlerFunc(a.webServer)))
	mux.Handle("PUT /api/v1/web/me/password", changing(a.webChangePassword))
	mux.Handle("POST /api/v1/web/me/confirm-password", user(a.webConfirmPassword))
	mux.Handle("GET /api/v1/web/devices", user(a.webDevices))
	mux.Handle("DELETE /api/v1/web/devices/{id}", user(a.webRemoveDevice))
	mux.Handle("POST /api/v1/web/devices/claim", user(a.webClaimDevice))
	// Household management (see web_household.go). Changes also need a
	// confirmed password (requireConfirmed); so does removing a TV or
	// another user's browser (webRemoveDevice).
	manager := func(h http.HandlerFunc) http.Handler { return web(a.requireManager(h)) }
	change := func(h http.HandlerFunc) http.Handler { return manager(a.requireConfirmed(h)) }
	mux.Handle("PUT /api/v1/web/devices/{id}", change(a.webLockDevice))
	mux.Handle("GET /api/v1/web/household", manager(a.webHousehold))
	mux.Handle("POST /api/v1/web/household/profiles", change(a.webCreateProfile))
	mux.Handle("PUT /api/v1/web/household/profiles/{id}", change(a.webUpdateProfile))
	mux.Handle("DELETE /api/v1/web/household/profiles/{id}", change(a.webDeleteProfile))
	mux.Handle("GET /api/v1/web/household/profiles/{id}/dependents", manager(a.webProfileDependents))
	mux.Handle("PUT /api/v1/web/household/profiles/{id}/pin", change(a.webSetPIN))
	mux.Handle("DELETE /api/v1/web/household/profiles/{id}/pin", change(a.webClearPIN))
	mux.Handle("PUT /api/v1/web/household/users/{id}", change(a.webUpdateUser))
	mux.Handle("DELETE /api/v1/web/household/users/{id}", change(a.webDeleteUser))
	mux.Handle("POST /api/v1/web/household/users/{id}/password-link", change(a.webUserPasswordLink))
	mux.Handle("DELETE /api/v1/web/household/users/{id}/sessions", change(a.webRevokeUserSessions))
	mux.Handle("POST /api/v1/web/household/invitations", change(a.webCreateInvitation))
	mux.Handle("POST /api/v1/web/household/invitations/{id}/reissue", change(a.webReissueInvitation))
	mux.Handle("DELETE /api/v1/web/household/invitations/{id}", change(a.webRevokeInvitation))
	mux.Handle("GET /api/v1/web/invitations/{token}", web(http.HandlerFunc(a.webInvitation)))
	mux.Handle("POST /api/v1/web/invitations/{token}/accept", web(http.HandlerFunc(a.webAcceptInvitation)))
	mux.Handle("GET /api/v1/web/password-links/{token}", web(http.HandlerFunc(a.webPasswordLink)))
	mux.Handle("POST /api/v1/web/password-links/{token}", web(http.HandlerFunc(a.webUsePasswordLink)))

	mux.Handle("GET /api/v1/home", ses(a.home))
	mux.Handle("GET /api/v1/screensaver", ses(a.screensaver))
	mux.Handle("GET /api/v1/items", ses(a.listItems))
	mux.Handle("GET /api/v1/items/{id}", ses(a.itemDetail))
	mux.Handle("GET /api/v1/items/{id}/related", ses(a.itemRelated))
	mux.Handle("GET /api/v1/items/{id}/trailer", ses(a.itemTrailer))
	mux.Handle("GET /api/v1/search", ses(a.search))
	mux.Handle("GET /api/v1/collections/{id}", ses(a.collection))
	mux.Handle("GET /api/v1/favorites", ses(a.favorites))
	mux.Handle("PUT /api/v1/favorites/{id}", ses(a.addFavorite))
	mux.Handle("DELETE /api/v1/favorites/{id}", ses(a.removeFavorite))
	mux.Handle("PUT /api/v1/items/{id}/track-choice", ses(a.putTrackChoice))
	mux.Handle("DELETE /api/v1/items/{id}/track-choice", ses(a.deleteTrackChoice))
	mux.Handle("PUT /api/v1/progress/{itemId}", ses(a.putProgress))
	mux.Handle("PUT /api/v1/watched/{itemId}", ses(a.putWatched))
	mux.Handle("DELETE /api/v1/continue/{itemId}", ses(a.deleteContinue))

	mux.Handle("POST /api/v1/play", ses(a.startPlay))
	mux.Handle("POST /api/v1/play/{session}/failed", ses(a.playFailed))
	mux.Handle("POST /api/v1/play/{session}/keepalive", ses(a.keepalive))
	mux.Handle("DELETE /api/v1/play/{session}", ses(a.stopPlay))
	// Token in the URL: HLS players and <track> send no headers.
	mux.HandleFunc("GET /api/v1/stream/{token}/{session}/{file}", a.stream)
	mux.HandleFunc("GET /api/v1/stream/{token}/{session}/subtitles/{name}", a.subtitles)
	mux.HandleFunc("GET /api/v1/images/{key}", a.image)
	// A YouTube trailer's stream; the unguessable id in the URL is the access
	// (HLS players send no headers), as for the streams above.
	if a.cfg.Trailers != nil && a.cfg.Trailers.Relay != nil {
		mux.Handle("/api/v1/trailers/relay/", a.cfg.Trailers.Relay)
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
	})
	return a.logSlow(cors(mux))
}

func (a *API) deviceRequest(w http.ResponseWriter, r *http.Request) {
	if !a.requestLimit.hit(clientKey(a.tvClientIP(r)), requestLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many requests, try again in a minute")
		return
	}
	var body struct {
		DeviceName string `json:"deviceName"`
		// SecretHash binds the code to this TV: exchanging it then needs
		// the secret (see auth.SecretHash). Optional for older TVs.
		SecretHash string `json:"secretHash"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.DeviceName)
	if name == "" {
		name = defaultDeviceName
	}
	code, exp, err := a.auth.RequestLocalCode(r.Context(), name, body.SecretHash)
	if errors.Is(err, auth.ErrInvalidSecretHash) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidSecretHash, err.Error())
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expiresAt": exp.UTC().Format(time.RFC3339)})
}

func (a *API) deviceExchange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code       string `json:"code"`
		DeviceName string `json:"deviceName"`
		Secret     string `json:"secret"` // needed when the code was requested with a secretHash
	}
	if !decode(w, r, &body) {
		return
	}
	tok, err := a.auth.Exchange(r.Context(), body.Code, body.DeviceName, clientKey(a.tvClientIP(r)), body.Secret)
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, err.Error())
		return
	case errors.Is(err, auth.ErrInvalidCode):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidPairingCode, err.Error())
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	// Connect codes have no name; without a name the device is called "Tv".
	if id, err := a.auth.AuthenticateToken(r.Context(), tok); err == nil {
		a.db.ExecContext(r.Context(), `UPDATE devices SET name = ? WHERE id = ? AND name = ''`, defaultDeviceName, id.DeviceID)
		var name string
		var byUser sql.NullString // the user who claimed the code, if they still exist
		if err := a.rd.QueryRowContext(r.Context(),
			`SELECT name, (SELECT username FROM users u WHERE u.id = devices.paired_by_user_id) FROM devices WHERE id = ?`,
			id.DeviceID).Scan(&name, &byUser); err != nil {
			a.log.Warn("reading the paired device failed", "err", err)
		} else {
			dev := id.DeviceID
			data := map[string]any{"name": name}
			if byUser.Valid {
				data["byUser"] = byUser.String
			}
			a.event(r.Context(), events.Event{Kind: events.KindDevicePaired, DeviceID: &dev, Data: data})
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"deviceToken": tok})
}

type profileJSON struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	HasPin bool   `json:"hasPin"`
	MaxAge *int   `json:"maxAge"` // age limit (an age of the rating systems, 0-18); null: no limit
	// HideSpoilers: episodes not watched yet show no image or description.
	HideSpoilers bool `json:"hideSpoilers"`
}

// profiles returns the profiles of a household, as the TV sees them.
// A device locked to a profile sees only that profile (lockedID != 0); a
// lock never falls back to the whole household.
func (a *API) profiles(ctx context.Context, householdID, lockedID int64) ([]profileJSON, error) {
	rows, err := a.rd.QueryContext(ctx, `SELECT id, name, color, pin_hash IS NOT NULL, max_age, hide_spoilers FROM profiles
		WHERE household_id = ? AND (? = 0 OR id = ?) ORDER BY id`, householdID, lockedID, lockedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []profileJSON{}
	for rows.Next() {
		var p profileJSON
		var maxAge sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.HasPin, &maxAge, &p.HideSpoilers); err != nil {
			return nil, err
		}
		if maxAge.Valid {
			v := int(maxAge.Int64)
			p.MaxAge = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ServerName is the name the admin gave the server, or the default.
func (a *API) ServerName(ctx context.Context) string {
	if n := a.setting(ctx, "server_name"); n != "" {
		return n
	}
	return defaultServerName
}

// serverInfo: GET /api/v1/server lists only the profiles of the TV's
// household, and gives the server's web address (url), its address on the
// local network (lanUrl), "" when there is none, and the profile the
// device is locked to (lockedProfileId, null when none).
func (a *API) serverInfo(w http.ResponseWriter, r *http.Request) {
	d, _ := auth.DeviceFromContext(r.Context())
	a.logClientVersion(r.URL.Query().Get("client"))
	ps, err := a.profiles(r.Context(), d.HouseholdID, d.LockedProfileID)
	if err != nil {
		a.internal(w, err)
		return
	}
	var locked *int64
	if d.LockedProfileID != 0 {
		locked = &d.LockedProfileID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":            a.ServerName(r.Context()),
		"version":         a.cfg.Version,
		"profiles":        ps,
		"url":             callURL(a.cfg.WebURL),
		"lanUrl":          callURL(a.cfg.LANURL),
		"lockedProfileId": locked,
		"apiLevel":        compat.APILevel,
		"notice":          a.serverNotice(),
		"features":        []string{"continueRemove"},
	})
}

// maxClientVersions caps the set of client versions already logged.
const maxClientVersions = 100

// logClientVersion logs a client version (the TV app sends tv/<version> as
// ?client=) once per distinct value per process. Empty values are ignored.
func (a *API) logClientVersion(v string) {
	if v == "" {
		return
	}
	v = truncateUTF8(v, 64)
	a.clientMu.Lock()
	if a.clientSeen[v] || len(a.clientSeen) >= maxClientVersions {
		a.clientMu.Unlock()
		return
	}
	if a.clientSeen == nil {
		a.clientSeen = map[string]bool{}
	}
	a.clientSeen[v] = true
	a.clientMu.Unlock()
	a.log.Info("client version", "client", v)
}

// serverNotice is the notice of GET /server: null, or a planned TV
// minimum above this server's API level.
func (a *API) serverNotice() any {
	if a.cfg.Updates != nil {
		if v, ok := a.cfg.Updates.Latest(); ok {
			if p := plannedNotice(v.TV); p != nil {
				return map[string]string{"kind": "server_too_old_soon", "date": p.From}
			}
		}
	}
	return nil
}

// callURL returns f(), or "" when f is nil.
func callURL(f func() string) string {
	if f == nil {
		return ""
	}
	return f()
}

func (a *API) selectProfile(w http.ResponseWriter, r *http.Request) {
	d, _ := auth.DeviceFromContext(r.Context())
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Pin string `json:"pin"`
	}
	if !decode(w, r, &body) {
		return
	}
	tok, err := a.auth.SelectProfile(r.Context(), d.ID, id, body.Pin)
	switch {
	case errors.Is(err, auth.ErrUnknownProfile):
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, err.Error())
	case errors.Is(err, auth.ErrProfileLocked):
		writeError(w, http.StatusForbidden, apierr.CodeProfileLocked, err.Error())
	case errors.Is(err, auth.ErrWrongPIN):
		if errors.Is(err, auth.ErrPINLocked) {
			// Someone keeps entering wrong PINs: tell the administrators.
			var name string
			if err := a.rd.QueryRowContext(r.Context(), `SELECT name FROM profiles WHERE id = ?`, id).Scan(&name); err != nil {
				a.log.Warn("reading the locked profile failed", "err", err)
			}
			dev := d.ID
			a.event(r.Context(), events.Event{Kind: events.KindPINLocked, DeviceID: &dev,
				Data: map[string]any{"profile": name, "device": d.Name}})
		}
		writeError(w, http.StatusForbidden, apierr.CodeWrongPIN, err.Error())
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, apierr.CodeTooManyPINAttempts, err.Error())
	case err != nil:
		a.internal(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"sessionToken": tok})
	}
}

// capsJSON is how the app sends capabilities and how they are stored.
type capsJSON struct {
	Video       []string `json:"video"`
	Audio       []string `json:"audio"`
	HDR10       bool     `json:"hdr10"`
	HLG         bool     `json:"hlg"`
	DolbyVision bool     `json:"dolbyVision"`
	MaxWidth    int      `json:"maxWidth"`
}

var codecAliases = map[string]string{
	"avc": "h264", "avc1": "h264", "h.264": "h264",
	"h265": "hevc", "h.265": "hevc", "hvc1": "hevc", "hev1": "hevc",
	"hevc-main-10": "hevc-main10", "hevcmain10": "hevc-main10", "h265-main10": "hevc-main10",
	"ac-3": "ac3", "e-ac-3": "eac3", "ec-3": "eac3", "ec3": "eac3",
	"mp4a": "aac", "dca": "dts",
}

// normalizeCodecs makes codec names lower case, without spaces, with fixed
// names for known aliases, deduplicated and capped.
func normalizeCodecs(in []string) []string {
	out := []string{}
	for _, c := range in {
		c = strings.ToLower(strings.TrimSpace(c))
		if a, ok := codecAliases[c]; ok {
			c = a
		}
		if c == "" || len(c) > 32 || slices.Contains(out, c) {
			continue
		}
		out = append(out, c)
		if len(out) == maxCapEntries {
			break
		}
	}
	return out
}

// capsOrDefault normalises the codec lists; an empty list means the default
// from the TV trial for that part (a TV without video or audio does not
// exist).
func capsOrDefault(video, audio []string) ([]string, []string) {
	video, audio = normalizeCodecs(video), normalizeCodecs(audio)
	def := play.DefaultCapabilities()
	if len(video) == 0 {
		video = def.Video
	}
	if len(audio) == 0 {
		audio = def.Audio
	}
	return video, audio
}

// putCapabilities: PUT /api/v1/capabilities {video, audio, hdr10, hlg,
// dolbyVision, maxWidth}. An empty video or audio list = default.
func (a *API) putCapabilities(w http.ResponseWriter, r *http.Request) {
	d, _ := auth.DeviceFromContext(r.Context())
	var c capsJSON
	if !decode(w, r, &c) {
		return
	}
	c.Video, c.Audio = capsOrDefault(c.Video, c.Audio)
	c.MaxWidth = max(c.MaxWidth, 0)
	b, _ := json.Marshal(c)
	if _, err := a.db.ExecContext(r.Context(), `UPDATE devices SET capabilities_json = ? WHERE id = ?`, string(b), d.ID); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// deviceCapabilities returns a device's stored capabilities, or the default
// from the TV trial.
func (a *API) deviceCapabilities(ctx context.Context, deviceID int64) play.Capabilities {
	var s string
	a.rd.QueryRowContext(ctx, `SELECT capabilities_json FROM devices WHERE id = ?`, deviceID).Scan(&s)
	var c capsJSON
	if s == "" || json.Unmarshal([]byte(s), &c) != nil {
		return play.DefaultCapabilities()
	}
	video, audio := capsOrDefault(c.Video, c.Audio)
	return play.Capabilities{Video: video, Audio: audio,
		HDR10: c.HDR10, HLG: c.HLG, DolbyVision: c.DolbyVision, MaxWidth: c.MaxWidth}
}
