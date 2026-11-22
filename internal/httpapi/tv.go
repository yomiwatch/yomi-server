package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/play"
)

const (
	requestLimit      = 5 // POST /devices/request per IP per minuut
	defaultDeviceName = "Tv"
	defaultServerName = "Yomi"
	maxCapEntries     = 32
)

// TVHandler geeft de handler van de tv-API (/api/v1/...), inclusief CORS
// en Private Network Access.
func (a *API) TVHandler() http.Handler {
	mux := http.NewServeMux()
	dev := func(h http.HandlerFunc) http.Handler { return a.auth.RequireDevice(h) }
	ses := func(h http.HandlerFunc) http.Handler { return a.auth.RequireSession(h) }

	mux.HandleFunc("POST /api/v1/devices/request", a.deviceRequest)
	mux.HandleFunc("POST /api/v1/devices/exchange", a.deviceExchange)
	mux.Handle("GET /api/v1/server", dev(a.serverInfo))
	mux.Handle("POST /api/v1/profiles/{id}/select", dev(a.selectProfile))
	mux.Handle("PUT /api/v1/capabilities", dev(a.putCapabilities))

	mux.Handle("GET /api/v1/home", ses(a.home))
	mux.Handle("GET /api/v1/items", ses(a.listItems))
	mux.Handle("GET /api/v1/items/{id}", ses(a.itemDetail))
	mux.Handle("GET /api/v1/search", ses(a.search))
	mux.Handle("GET /api/v1/favorites", ses(a.favorites))
	mux.Handle("PUT /api/v1/favorites/{id}", ses(a.addFavorite))
	mux.Handle("DELETE /api/v1/favorites/{id}", ses(a.removeFavorite))
	mux.Handle("PUT /api/v1/progress/{itemId}", ses(a.putProgress))

	mux.Handle("POST /api/v1/play", ses(a.startPlay))
	mux.Handle("POST /api/v1/play/{session}/failed", ses(a.playFailed))
	mux.Handle("POST /api/v1/play/{session}/keepalive", ses(a.keepalive))
	mux.Handle("DELETE /api/v1/play/{session}", ses(a.stopPlay))
	// Token in de URL: HLS-spelers en <track> sturen geen headers mee.
	mux.HandleFunc("GET /api/v1/stream/{token}/{session}/{file}", a.stream)
	mux.HandleFunc("GET /api/v1/subtitles/{fileId}/{name}", a.subtitles)
	mux.HandleFunc("GET /api/v1/images/{key}", a.image)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "niet gevonden")
	})
	return cors(mux)
}

func (a *API) deviceRequest(w http.ResponseWriter, r *http.Request) {
	if !a.requestLimit.hit(a.tvClientIP(r), requestLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, "te veel aanvragen, probeer het over een minuut opnieuw")
		return
	}
	var body struct {
		DeviceName string `json:"deviceName"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.DeviceName)
	if name == "" {
		name = defaultDeviceName
	}
	code, exp, err := a.auth.RequestLocalCode(r.Context(), name)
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
	}
	if !decode(w, r, &body) {
		return
	}
	tok, err := a.auth.Exchange(r.Context(), body.Code, body.DeviceName, a.tvClientIP(r))
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	case errors.Is(err, auth.ErrInvalidCode):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	// Connect-codes hebben geen naam; zonder naam heet het apparaat "Tv".
	if id, err := a.auth.AuthenticateToken(r.Context(), tok); err == nil {
		a.db.ExecContext(r.Context(), `UPDATE devices SET name = ? WHERE id = ? AND name = ''`, defaultDeviceName, id.DeviceID)
	}
	writeJSON(w, http.StatusOK, map[string]string{"deviceToken": tok})
}

type profileJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	HasPin  bool   `json:"hasPin"`
	IsAdmin bool   `json:"isAdmin"`
}

func (a *API) profiles(ctx context.Context) ([]profileJSON, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, name, color, pin_hash IS NOT NULL, is_admin FROM profiles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []profileJSON{}
	for rows.Next() {
		var p profileJSON
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.HasPin, &p.IsAdmin); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (a *API) serverName(ctx context.Context) string {
	if n := a.setting(ctx, "server_name"); n != "" {
		return n
	}
	return defaultServerName
}

func (a *API) serverInfo(w http.ResponseWriter, r *http.Request) {
	ps, err := a.profiles(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":     a.serverName(r.Context()),
		"version":  a.cfg.Version,
		"profiles": ps,
	})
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
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, auth.ErrWrongPIN):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case err != nil:
		a.internal(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"sessionToken": tok})
	}
}

// capsJSON is hoe de app capabilities stuurt en hoe ze bewaard worden.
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

// normalizeCodecs maakt codecnamen klein, zonder spaties, met vaste namen
// voor bekende aliassen, ontdubbeld en begrensd.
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

// capsOrDefault normaliseert de codeclijsten; een lege lijst betekent de
// standaard uit de tv-proef voor dat deel (een tv zonder video of audio
// bestaat niet).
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
// dolbyVision, maxWidth}. Een lege video- of audiolijst = standaard.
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

// deviceCapabilities geeft de bewaarde capabilities van een apparaat, of de
// standaard uit de tv-proef.
func (a *API) deviceCapabilities(ctx context.Context, deviceID int64) play.Capabilities {
	var s string
	a.db.QueryRowContext(ctx, `SELECT capabilities_json FROM devices WHERE id = ?`, deviceID).Scan(&s)
	var c capsJSON
	if s == "" || json.Unmarshal([]byte(s), &c) != nil {
		return play.DefaultCapabilities()
	}
	video, audio := capsOrDefault(c.Video, c.Audio)
	return play.Capabilities{Video: video, Audio: audio,
		HDR10: c.HDR10, HLG: c.HLG, DolbyVision: c.DolbyVision, MaxWidth: c.MaxWidth}
}
