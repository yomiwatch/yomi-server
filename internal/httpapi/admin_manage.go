package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flowan/yomi-connect/protocol"
	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/connect"
	"github.com/flowan/yomi-server/internal/hw"
)

const maxNameRunes = 64

var (
	colorRe    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	languageRe = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
)

// --- profielen ---

func (a *API) listProfiles(w http.ResponseWriter, r *http.Request) {
	ps, err := a.profiles(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

type profileBody struct {
	Name    *string `json:"name"`
	Color   *string `json:"color"`
	IsAdmin *bool   `json:"isAdmin"`
	Pin     string  `json:"pin"` // alleen bij aanmaken; leeg = geen pincode
}

func checkProfile(b profileBody) string {
	if b.Name != nil {
		n := strings.TrimSpace(*b.Name)
		if n == "" || utf8.RuneCountInString(n) > maxNameRunes {
			return "naam moet 1 tot 64 tekens hebben"
		}
		*b.Name = n
	}
	if b.Color != nil && *b.Color != "" && !colorRe.MatchString(*b.Color) {
		return "kleur moet de vorm #RRGGBB hebben"
	}
	return ""
}

func (a *API) createProfile(w http.ResponseWriter, r *http.Request) {
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	if b.Name == nil {
		writeError(w, http.StatusBadRequest, "naam ontbreekt")
		return
	}
	if msg := checkProfile(b); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	color := ""
	if b.Color != nil {
		color = *b.Color
	}
	// Het eerste profiel is de beheerder (alleen een label voor de tv;
	// het geeft nooit toegang tot de beheer-API).
	var count int
	a.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM profiles`).Scan(&count)
	isAdmin := count == 0
	if b.IsAdmin != nil {
		isAdmin = *b.IsAdmin
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO profiles(name, color, is_admin) VALUES(?, ?, ?)`, *b.Name, color, isAdmin)
	if err != nil {
		a.internal(w, err)
		return
	}
	id, _ := res.LastInsertId()
	if b.Pin != "" {
		if err := a.auth.SetPIN(r.Context(), id, b.Pin); err != nil {
			a.db.ExecContext(r.Context(), `DELETE FROM profiles WHERE id = ?`, id)
			a.pinError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, profileJSON{ID: id, Name: *b.Name, Color: color, HasPin: b.Pin != "", IsAdmin: isAdmin})
}

func (a *API) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	if msg := checkProfile(b); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE profiles SET name = COALESCE(?, name), color = COALESCE(?, color),
		is_admin = COALESCE(?, is_admin) WHERE id = ?`, b.Name, b.Color, b.IsAdmin, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "profiel niet gevonden")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "profiel niet gevonden")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pinError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidPIN):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrUnknownProfile):
		writeError(w, http.StatusNotFound, "profiel niet gevonden")
	default:
		a.internal(w, err)
	}
}

func (a *API) setPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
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

func (a *API) clearPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.auth.ClearPIN(r.Context(), id); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- apparaten ---

type deviceJSON struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	CreatedAt    time.Time `json:"createdAt"`
	LastSeen     time.Time `json:"lastSeen"`
	Capabilities *capsJSON `json:"capabilities"`
}

func (a *API) listDevices(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.QueryContext(r.Context(), `SELECT id, name, created_at, last_seen, capabilities_json FROM devices ORDER BY id`)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []deviceJSON{}
	for rows.Next() {
		var d deviceJSON
		var created, seen int64
		var caps string
		if err := rows.Scan(&d.ID, &d.Name, &created, &seen, &caps); err != nil {
			a.internal(w, err)
			return
		}
		d.CreatedAt, d.LastSeen = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC()
		if caps != "" {
			var c capsJSON
			if json.Unmarshal([]byte(caps), &c) == nil {
				d.Capabilities = &c
			}
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

// claimDevice: POST /admin/api/v1/devices/claim {code}. Eerst als lokale
// code goedkeuren; is die onbekend, dan claimen bij Yomi Connect.
func (a *API) claimDevice(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &b) {
		return
	}
	err := a.auth.Approve(r.Context(), b.Code)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]string{"source": "lokaal"})
		return
	}
	if !errors.Is(err, auth.ErrCodeNotApprovable) {
		a.internal(w, err)
		return
	}
	if a.cfg.Connect == nil {
		writeError(w, http.StatusNotFound, "onbekende of verlopen koppelcode")
		return
	}
	err = a.cfg.Connect.Claim(r.Context(), b.Code)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"source": "connect"})
	case errors.Is(err, connect.ErrCodeUnknown):
		writeError(w, http.StatusNotFound, "onbekende of verlopen koppelcode")
	case errors.Is(err, connect.ErrCodeUsed):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, connect.ErrTooMany):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, connect.ErrNotRegistered), errors.Is(err, connect.ErrNoAddress):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, connect.ErrUnavailable):
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		a.log.Warn("koppelcode claimen mislukt", "err", err)
		writeError(w, http.StatusBadGateway, "koppelen via Yomi Connect is mislukt")
	}
}

func (a *API) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.auth.RemoveDevice(r.Context(), id); err != nil {
		a.internal(w, err)
		return
	}
	a.mu.Lock()
	var stop []string
	for sid, rec := range a.plays {
		if rec.deviceID == id {
			stop = append(stop, sid)
			delete(a.plays, sid)
		}
	}
	a.mu.Unlock()
	for _, sid := range stop {
		a.cfg.Player.Stop(sid)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- instellingen ---

type settingsJSON struct {
	ServerName    string `json:"serverName"`
	Language      string `json:"language"`
	HasOwnTMDBKey bool   `json:"hasOwnTmdbKey"`
	TMDBKeySource string `json:"tmdbKeySource"` // "eigen", "connect", "ingebouwd" of ""
	CustomURL     string `json:"customUrl"`
}

func (a *API) currentSettings(r *http.Request) settingsJSON {
	ctx := r.Context()
	s := settingsJSON{ServerName: a.serverName(ctx), Language: a.setting(ctx, "language"),
		CustomURL: a.setting(ctx, "custom_url")}
	if s.Language == "" {
		s.Language = "nl-NL"
	}
	switch {
	case a.setting(ctx, "tmdb_key") != "":
		s.HasOwnTMDBKey, s.TMDBKeySource = true, "eigen"
	case a.cfg.Connect != nil && a.cfg.Connect.TMDBKey() != "":
		s.TMDBKeySource = "connect"
	case a.cfg.BuiltinTMDBKey != "":
		s.TMDBKeySource = "ingebouwd"
	}
	return s
}

// getSettings geeft de instellingen; de TMDB-sleutel zelf komt nooit terug.
func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.currentSettings(r))
}

// putSettings wijzigt alleen meegestuurde velden. tmdbKey "" wist de eigen
// sleutel, customUrl "" wist het eigen adres (wordt na herstart actief).
func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ServerName *string `json:"serverName"`
		Language   *string `json:"language"`
		TMDBKey    *string `json:"tmdbKey"`
		CustomURL  *string `json:"customUrl"`
	}
	if !decode(w, r, &b) {
		return
	}
	set := map[string]string{}
	if b.ServerName != nil {
		n := strings.TrimSpace(*b.ServerName)
		if n == "" || utf8.RuneCountInString(n) > maxNameRunes {
			writeError(w, http.StatusBadRequest, "servernaam moet 1 tot 64 tekens hebben")
			return
		}
		set["server_name"] = n
	}
	if b.Language != nil {
		if !languageRe.MatchString(*b.Language) {
			writeError(w, http.StatusBadRequest, "taal moet de vorm nl-NL hebben")
			return
		}
		set["language"] = *b.Language
	}
	if b.TMDBKey != nil {
		k := strings.TrimSpace(*b.TMDBKey)
		if len(k) > 512 || strings.ContainsAny(k, " \t\r\n") {
			writeError(w, http.StatusBadRequest, "ongeldige TMDB-sleutel")
			return
		}
		set["tmdb_key"] = k
	}
	if b.CustomURL != nil {
		u := strings.TrimSpace(*b.CustomURL)
		if u != "" {
			if err := protocol.ValidCustomURL(u, connect.Zone); err != nil {
				writeError(w, http.StatusBadRequest, "eigen adres is ongeldig: "+err.Error())
				return
			}
		}
		set["custom_url"] = u
	}
	for k, v := range set {
		if err := a.setSetting(r.Context(), k, v); err != nil {
			a.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, a.currentSettings(r))
}

// hardwareRetestTimeout begrenst "Hardware opnieuw testen"; een variabele voor tests.
var hardwareRetestTimeout = 2 * time.Minute

// retestHardware: POST /admin/api/v1/hardware/test. De test loopt los van
// het verzoek (een gesloten browsertab breekt hem niet af) met een limiet
// van twee minuten; is die verstreken, dan blijft de vorige hardware.
func (a *API) retestHardware(w http.ResponseWriter, r *http.Request) {
	if a.cfg.RetestHardware == nil {
		writeError(w, http.StatusServiceUnavailable, "hardware testen is niet beschikbaar")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), hardwareRetestTimeout)
	defer cancel()
	h := a.cfg.RetestHardware(ctx)
	if ctx.Err() != nil { // half afgemaakte test: zou ten onrechte "cpu" geven
		writeError(w, http.StatusGatewayTimeout, "de hardwaretest duurde te lang; de vorige instelling blijft in gebruik")
		return
	}
	if err := hw.Save(ctx, a.db, h); err != nil {
		a.internal(w, err)
		return
	}
	a.mu.Lock()
	a.hardware = h
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, h)
}

// --- afspeelstoringen ---

type failureJSON struct {
	Signature    string     `json:"signature"`
	Count        int        `json:"count"`
	LastFailedAt *time.Time `json:"lastFailedAt"` // null: van vóór deze versie
	Active       bool       `json:"active"`       // telt mee bij de afspeelbeslissing
}

func (a *API) deviceExists(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	var one int
	err := a.db.QueryRowContext(r.Context(), `SELECT 1 FROM devices WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "apparaat niet gevonden")
		return 0, false
	}
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	return id, true
}

// listFailures: GET /admin/api/v1/devices/{id}/failures.
func (a *API) listFailures(w http.ResponseWriter, r *http.Request) {
	id, ok := a.deviceExists(w, r)
	if !ok {
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT signature, count, last_failed FROM play_failures
		WHERE device_id = ? ORDER BY signature`, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []failureJSON{}
	for rows.Next() {
		var f failureJSON
		var last int64
		if err := rows.Scan(&f.Signature, &f.Count, &last); err != nil {
			a.internal(w, err)
			return
		}
		if last > 0 {
			t := time.Unix(last, 0).UTC()
			f.LastFailedAt = &t
		}
		f.Active = f.Count >= failureThreshold
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// clearFailures: DELETE /admin/api/v1/devices/{id}/failures wist alle
// storingen van een apparaat; daarna wordt weer zo licht mogelijk afgespeeld.
func (a *API) clearFailures(w http.ResponseWriter, r *http.Request) {
	id, ok := a.deviceExists(w, r)
	if !ok {
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM play_failures WHERE device_id = ?`, id); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- status ---

type sessionStatus struct {
	SessionID   string    `json:"sessionId"`
	DeviceName  string    `json:"deviceName"`
	ProfileName string    `json:"profileName"`
	ItemTitle   string    `json:"itemTitle"`
	Method      string    `json:"method"`
	StartedAt   time.Time `json:"startedAt"`
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	type scanJSON struct {
		LibraryID int64   `json:"libraryId"`
		Progress  float64 `json:"progress"`
	}
	scans := []scanJSON{}
	if a.cfg.Scanner != nil {
		for id, p := range a.cfg.Scanner.Progress() {
			scans = append(scans, scanJSON{id, p})
		}
	}
	a.mu.Lock()
	recs := make([]playRecord, 0, len(a.plays))
	for _, rec := range a.plays {
		recs = append(recs, *rec)
	}
	a.mu.Unlock()
	sessions := []sessionStatus{}
	for _, rec := range recs {
		s := sessionStatus{SessionID: rec.sessionID, Method: rec.decision.Method, StartedAt: rec.started.UTC()}
		err := a.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT name FROM devices WHERE id = ?), ''),
			COALESCE((SELECT name FROM profiles WHERE id = ?), ''), COALESCE((SELECT title FROM items WHERE id = ?), '')`,
			rec.deviceID, rec.profileID, rec.itemID).Scan(&s.DeviceName, &s.ProfileName, &s.ItemTitle)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			a.internal(w, err)
			return
		}
		sessions = append(sessions, s)
	}
	conn := map[string]any{"enabled": a.cfg.Connect != nil, "customUrl": a.cfg.CustomURL}
	if a.cfg.Connect != nil {
		conn["id"] = a.cfg.Connect.ID()
		conn["hostname"] = a.cfg.Connect.Hostname()
		conn["registered"] = a.cfg.Connect.ID() != ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  a.cfg.Version,
		"scans":    scans,
		"sessions": sessions,
		"hardware": a.currentHardware(),
		"connect":  conn,
	})
}
