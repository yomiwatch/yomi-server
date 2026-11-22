package httpapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/catalog"
	"github.com/flowan/yomi-server/internal/hw"
	"github.com/flowan/yomi-server/internal/play"
	"github.com/flowan/yomi-server/internal/probe"
)

const (
	readyTimeout  = 15 * time.Second
	playRecordTTL = 12 * time.Hour // ruim langer dan elke film; sessies zelf stoppen na 60 s stilte
)

// playRecord koppelt een HLS-sessie aan het apparaat en profiel dat hem
// startte; alleen die mogen de stroom ophalen, melden en stoppen.
type playRecord struct {
	sessionID string
	deviceID  int64
	profileID int64
	itemID    int64
	fileID    int64
	decision  play.Decision
	info      probe.Info
	started   time.Time
	reported  map[string]bool // signaturen die deze sessie al meldde (onder API.mu)
}

// notReadyError: de sessie startte maar ffmpeg leverde geen playlist.
type notReadyError struct{ err error }

func (e notReadyError) Error() string { return "sessie niet klaar: " + e.err.Error() }

// startReady start een sessie en wacht op de playlist; lukt dat niet, dan
// wordt de sessie gestopt en is de fout een notReadyError.
func (a *API) startReady(ctx context.Context, path string, d play.Decision, startS float64, h hw.Hardware) (Stream, error) {
	s, err := a.cfg.Player.Start(ctx, path, d, startS, h)
	if err != nil {
		return nil, err
	}
	wctx, cancel := context.WithTimeout(ctx, readyTimeout)
	err = s.WaitReady(wctx)
	cancel()
	if err != nil {
		a.cfg.Player.Stop(s.SessionID())
		return nil, notReadyError{err}
	}
	return s, nil
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) <= len(p) || !strings.EqualFold(h[:len(p)], p) {
		return ""
	}
	return strings.TrimSpace(h[len(p):])
}

type decisionJSON struct {
	Method        string   `json:"method"`
	VideoCodec    string   `json:"videoCodec"`
	AudioCodec    string   `json:"audioCodec"`
	AudioIndex    int      `json:"audioIndex"`
	AudioChannels int      `json:"audioChannels"`
	Subtitle      string   `json:"subtitle"`
	SubtitleIndex int      `json:"subtitleIndex"`
	Warnings      []string `json:"warnings"`
}

type subtitleJSON struct {
	Index    int    `json:"index"`
	Language string `json:"language"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url"`
}

// startPlay: POST /api/v1/play {itemId, startSeconds, audioIndex, subtitleIndex}
// → {sessionId, playlistUrl, startSeconds, durationS, decision, subtitles}.
//
// Spoelen: ffmpeg zoekt met -ss vóór -i, dus de stroom begint rond mediatijd
// 0 en bij ompakken op het keyframe vóór startSeconds. Het antwoord geeft
// startSeconds terug; de app telt dat op bij de tijd van de speler
// (streamtijd 0 = startSeconds). Spoelen buiten het al gemaakte stuk: de
// app stopt de sessie (DELETE) en vraagt een nieuwe aan met startSeconds.
// playlistUrl en ondertitel-URL's zijn relatief aan de basis van de API en
// bevatten het sessietoken, omdat HLS-spelers geen headers meesturen.
// subtitles bevat alleen tekstsporen; hun cues staan in mediatijd, dus de
// app trekt startSeconds ervan af. Is er een tekstspoor gekozen, dan begint
// de omzetting daarvan meteen op de achtergrond.
// Een nieuw verzoek stopt eerst de vorige sessies van hetzelfde apparaat en
// profiel (de app speelt één ding tegelijk af).
func (a *API) startPlay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dev, _ := auth.DeviceFromContext(ctx)
	prof, _ := auth.ProfileFromContext(ctx)
	var body struct {
		ItemID        int64   `json:"itemId"`
		StartSeconds  float64 `json:"startSeconds"`
		AudioIndex    *int    `json:"audioIndex"`
		SubtitleIndex *int    `json:"subtitleIndex"`
	}
	if !decode(w, r, &body) {
		return
	}
	if math.IsNaN(body.StartSeconds) || math.IsInf(body.StartSeconds, 0) || body.StartSeconds < 0 {
		writeError(w, http.StatusBadRequest, "ongeldige startpositie")
		return
	}
	file, err := a.catalog.PlayableFile(ctx, body.ItemID)
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, "item niet gevonden of niet af te spelen")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if file.Problem != "" || file.Info.Video.Codec == "" {
		writeError(w, http.StatusConflict, "dit bestand kan niet worden afgespeeld: het kon niet goed worden ingelezen")
		return
	}

	req := play.Request{AudioIndex: -1, SubtitleIndex: -1}
	if body.AudioIndex != nil {
		req.AudioIndex = *body.AudioIndex
	}
	if body.SubtitleIndex != nil {
		req.SubtitleIndex = *body.SubtitleIndex
	}
	hwInfo := a.currentHardware()
	hwVideo := hwInfo.Kind != "" && hwInfo.Kind != "cpu" && hwInfo.H264
	req.HWVideo, req.HWHEVC = hwVideo, hwVideo && hwInfo.HEVC
	if !hwVideo {
		hwInfo = hw.Hardware{Kind: "cpu"}
	}
	failures, err := a.deviceFailures(ctx, dev.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	caps := a.deviceCapabilities(ctx, dev.ID)
	d := play.Decide(file.Info, caps, req, failures)
	a.stopSessionsOf(dev.ID, prof.ID)

	s, err := a.startReady(ctx, file.Path, d, body.StartSeconds, hwInfo)
	var nr notReadyError
	if errors.As(err, &nr) {
		a.log.Warn("afspelen starten mislukt", "item", body.ItemID, "methode", d.Method, "err", nr.err)
		// ffmpeg faalde op de server: één nieuwe poging met de volgende
		// zwaardere stap. Werkt die, dan is dat zeker en wordt de stap voor
		// dit apparaat onthouden (count 2). Faalt ook die, dan ligt het aan
		// het bestand en wordt niets onthouden.
		if sig := serverFailureSignature(d, file.Info); sig != "" {
			d2 := play.Decide(file.Info, caps, req, append(slices.Clone(failures), sig))
			if d2.Method != d.Method || d2.VideoCodec != d.VideoCodec || d2.AudioCodec != d.AudioCodec {
				s, err = a.startReady(ctx, file.Path, d2, body.StartSeconds, hwInfo)
				if err == nil {
					d = d2
					if rerr := a.recordFailure(ctx, dev.ID, sig, true); rerr != nil {
						a.log.Warn("afspeelstoring opslaan mislukt", "err", rerr)
					}
				} else if errors.As(err, &nr) {
					a.log.Warn("ook zwaardere afspeelstap mislukt", "item", body.ItemID, "methode", d2.Method, "err", nr.err)
				}
			}
		}
	}
	switch {
	case errors.Is(err, play.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	case errors.Is(err, play.ErrNoSpace):
		writeError(w, http.StatusInsufficientStorage, err.Error())
		return
	case errors.As(err, &nr):
		writeError(w, http.StatusBadGateway, "afspelen kon niet worden gestart: ffmpeg gaf een fout bij dit bestand")
		return
	case err != nil:
		a.internal(w, fmt.Errorf("sessie starten: %w", err))
		return
	}

	rec := &playRecord{sessionID: s.SessionID(), deviceID: dev.ID, profileID: prof.ID, itemID: body.ItemID,
		fileID: file.ID, decision: d, info: file.Info, started: a.now()}
	a.mu.Lock()
	for id, old := range a.plays {
		if a.now().Sub(old.started) > playRecordTTL {
			delete(a.plays, id)
		}
	}
	a.plays[rec.sessionID] = rec
	a.mu.Unlock()

	if d.Subtitle == "vtt" {
		a.startSubtitle(file.ID, d.SubtitleIndex, file.Path)
	}

	tok := bearerToken(r)
	subs := []subtitleJSON{}
	for _, st := range file.Info.Subtitles {
		if !isTextTrack(st) {
			continue
		}
		subs = append(subs, subtitleJSON{Index: st.Index, Language: st.Language, Title: st.Title,
			URL: fmt.Sprintf("/api/v1/subtitles/%d/%d.vtt?t=%s", file.ID, st.Index, tok)})
	}
	warnings := d.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId":    rec.sessionID,
		"playlistUrl":  "/api/v1/stream/" + tok + "/" + rec.sessionID + "/index.m3u8",
		"startSeconds": body.StartSeconds,
		"durationS":    file.Info.DurationS,
		"decision": decisionJSON{Method: d.Method, VideoCodec: d.VideoCodec, AudioCodec: d.AudioCodec,
			AudioIndex: d.AudioIndex, AudioChannels: d.AudioChannels, Subtitle: d.Subtitle,
			SubtitleIndex: d.SubtitleIndex, Warnings: warnings},
		"subtitles": subs,
	})
}

// stopSessionsOf stopt de lopende sessies van een apparaat en profiel.
func (a *API) stopSessionsOf(deviceID, profileID int64) {
	a.mu.Lock()
	var stop []string
	for id, rec := range a.plays {
		if rec.deviceID == deviceID && rec.profileID == profileID {
			stop = append(stop, id)
			delete(a.plays, id)
		}
	}
	a.mu.Unlock()
	for _, id := range stop {
		a.cfg.Player.Stop(id)
	}
}

// failureThreshold: zoveel meldingen van de app zijn nodig voordat een
// signatuur telt; één melding kan toeval zijn (netwerk, app). Storingen
// die de server zelf ziet, krijgen meteen deze waarde.
const failureThreshold = 2

func (a *API) deviceFailures(ctx context.Context, deviceID int64) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT signature FROM play_failures WHERE device_id = ? AND count >= ?`, deviceID, failureThreshold)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// record geeft de sessie als die van dit apparaat en profiel is.
func (a *API) record(sessionID string, deviceID, profileID int64) *playRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec := a.plays[sessionID]
	if rec == nil || rec.deviceID != deviceID || rec.profileID != profileID {
		return nil
	}
	return rec
}

func (a *API) forget(sessionID string) {
	a.mu.Lock()
	delete(a.plays, sessionID)
	a.mu.Unlock()
}

func (a *API) ownRecord(w http.ResponseWriter, r *http.Request) *playRecord {
	dev, _ := auth.DeviceFromContext(r.Context())
	prof, _ := auth.ProfileFromContext(r.Context())
	rec := a.record(r.PathValue("session"), dev.ID, prof.ID)
	if rec == nil {
		writeError(w, http.StatusNotFound, "afspeelsessie niet gevonden")
	}
	return rec
}

// failureSignatures geeft de signaturen van wat de tv ongewijzigd (of als
// zware omzetting) kreeg en dus kan falen. stage "" = video en audio.
func failureSignatures(d play.Decision, info probe.Info, stage string) []string {
	var out []string
	if stage == "" || stage == "video" {
		switch {
		case d.VideoCopy:
			out = append(out, play.VideoSignature(info.Video))
		case d.VideoCodec == "hevc":
			out = append(out, "video-hevc")
		}
	}
	if stage == "" || stage == "audio" {
		i := slices.IndexFunc(info.Audio, func(x probe.Audio) bool { return x.Index == d.AudioIndex })
		switch {
		case d.AudioCodec == "copy" && i >= 0:
			out = append(out, play.AudioSignature(info.Audio[i]))
		case d.AudioCodec == "eac3":
			out = append(out, "audio-eac3")
		}
	}
	return out
}

// serverFailureSignature kiest bij een ffmpeg-fout op de server één
// signatuur: de lichtste volgende stap (eerst de HEVC-encoder, dan audio,
// dan video), zodat één fout niet meteen alles zwaarder maakt. "" = er is
// geen zwaardere stap.
func serverFailureSignature(d play.Decision, info probe.Info) string {
	if d.VideoCodec == "hevc" {
		return "video-hevc"
	}
	if s := failureSignatures(d, info, "audio"); len(s) > 0 {
		return s[0]
	}
	if s := failureSignatures(d, info, "video"); len(s) > 0 {
		return s[0]
	}
	return ""
}

// recordFailure telt een storing voor een apparaat. Een melding van de app
// telt één op; een storing die de server zelf zag, is zeker en krijgt
// meteen failureThreshold.
func (a *API) recordFailure(ctx context.Context, deviceID int64, sig string, server bool) error {
	q := `INSERT INTO play_failures(device_id, signature, count, last_failed) VALUES(?, ?, 1, ?)
		ON CONFLICT(device_id, signature) DO UPDATE SET count = count + 1, last_failed = excluded.last_failed`
	args := []any{deviceID, sig, a.now().Unix()}
	if server {
		q = `INSERT INTO play_failures(device_id, signature, count, last_failed) VALUES(?, ?, ?, ?)
			ON CONFLICT(device_id, signature) DO UPDATE SET count = max(count, excluded.count), last_failed = excluded.last_failed`
		args = []any{deviceID, sig, failureThreshold, a.now().Unix()}
	}
	_, err := a.db.ExecContext(ctx, q, args...)
	return err
}

// playFailed: POST /api/v1/play/{session}/failed {stage: "video"|"audio"}
// (stage weglaten = beide) onthoudt voor dit apparaat wat niet werkte. Een
// signatuur telt pas vanaf twee meldingen (uit verschillende sessies; een
// sessie telt één keer), daarna kiest het volgende verzoek een zwaardere
// stap. Is er geen zwaardere stap meer (video al H.264, audio al omgezet),
// dan 409.
func (a *API) playFailed(w http.ResponseWriter, r *http.Request) {
	rec := a.ownRecord(w, r)
	if rec == nil {
		return
	}
	var body struct {
		Stage string `json:"stage"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Stage != "" && body.Stage != "video" && body.Stage != "audio" {
		writeError(w, http.StatusBadRequest, `stage moet "video" of "audio" zijn`)
		return
	}
	sigs := failureSignatures(rec.decision, rec.info, body.Stage)
	if len(sigs) == 0 {
		writeError(w, http.StatusConflict, "geen zwaardere afspeelstap beschikbaar")
		return
	}
	var todo []string
	a.mu.Lock()
	if rec.reported == nil {
		rec.reported = map[string]bool{}
	}
	for _, sig := range sigs {
		if !rec.reported[sig] {
			rec.reported[sig] = true
			todo = append(todo, sig)
		}
	}
	a.mu.Unlock()
	for _, sig := range todo {
		if err := a.recordFailure(r.Context(), rec.deviceID, sig, false); err != nil {
			a.internal(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// keepalive: POST /api/v1/play/{session}/keepalive houdt een sessie in
// leven. De app stuurt dit elke 30 s zolang de speler pauzeert: een klare
// playlist (ENDLIST) wordt dan niet meer opgehaald, en een sessie zonder
// verzoeken wordt na 60 s (lopend) of 30 minuten (klaar) opgeruimd.
func (a *API) keepalive(w http.ResponseWriter, r *http.Request) {
	rec := a.ownRecord(w, r)
	if rec == nil {
		return
	}
	if !a.touchSession(rec.sessionID) {
		writeError(w, http.StatusNotFound, "afspeelsessie is gestopt")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// touchSession markeert een sessie als gebruikt; false als de speler haar
// al heeft opgeruimd.
func (a *API) touchSession(sessionID string) bool {
	if _, ok := a.cfg.Player.Get(sessionID); !ok {
		a.forget(sessionID)
		return false
	}
	return true
}

func (a *API) stopPlay(w http.ResponseWriter, r *http.Request) {
	rec := a.ownRecord(w, r)
	if rec == nil {
		return
	}
	a.cfg.Player.Stop(rec.sessionID)
	a.forget(rec.sessionID)
	w.WriteHeader(http.StatusNoContent)
}

// urlIdentity controleert een token uit de URL; alleen een sessietoken
// (met profiel) telt.
func (a *API) urlIdentity(w http.ResponseWriter, r *http.Request, raw string) (auth.Identity, bool) {
	id, err := a.auth.AuthenticateToken(r.Context(), raw)
	if err != nil || id.ProfileID == 0 {
		writeError(w, http.StatusUnauthorized, "niet aangemeld of ongeldig token")
		return auth.Identity{}, false
	}
	return id, true
}

var streamTypes = map[string]string{
	".m3u8": "application/vnd.apple.mpegurl",
	".mp4":  "video/mp4",
	".m4s":  "video/iso.segment",
}

// stream: GET /api/v1/stream/{token}/{session}/{file} levert playlist en
// segmenten. Het token staat in het pad: hls.js laat de query weg bij
// segmenten die relatief aan de playlist staan.
func (a *API) stream(w http.ResponseWriter, r *http.Request) {
	id, ok := a.urlIdentity(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	sessionID := r.PathValue("session")
	if a.record(sessionID, id.DeviceID, id.ProfileID) == nil {
		writeError(w, http.StatusNotFound, "afspeelsessie niet gevonden")
		return
	}
	s, ok := a.cfg.Player.Get(sessionID)
	if !ok {
		a.forget(sessionID)
		writeError(w, http.StatusNotFound, "afspeelsessie is gestopt")
		return
	}
	name := r.PathValue("file")
	p, ok := s.Path(name)
	ct := streamTypes[filepath.Ext(name)]
	if !ok || ct == "" {
		writeError(w, http.StatusNotFound, "bestand niet gevonden")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeError(w, http.StatusNotFound, "bestand (nog) niet beschikbaar")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		a.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	if ct == streamTypes[".m3u8"] {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}
