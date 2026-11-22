package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/catalog"
	"github.com/flowan/yomi-server/internal/play"
	"github.com/flowan/yomi-server/internal/probe"
)

const (
	readyTimeout    = 15 * time.Second
	playRecordTTL   = 12 * time.Hour // ruim langer dan elke film; sessies zelf stoppen na 60 s stilte
	subtitleTimeout = 60 * time.Second
	maxSubtitleSize = 16 << 20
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
	req.HWVideo = hwInfo.Kind != "" && hwInfo.Kind != "cpu"
	failures, err := a.deviceFailures(ctx, dev.ID)
	if err != nil {
		a.internal(w, err)
		return
	}
	d := play.Decide(file.Info, a.deviceCapabilities(ctx, dev.ID), req, failures)

	s, err := a.cfg.Player.Start(ctx, file.Path, d, body.StartSeconds, hwInfo)
	if errors.Is(err, play.ErrBusy) {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		a.internal(w, fmt.Errorf("sessie starten: %w", err))
		return
	}
	wctx, cancel := context.WithTimeout(ctx, readyTimeout)
	err = s.WaitReady(wctx)
	cancel()
	if err != nil {
		a.cfg.Player.Stop(s.SessionID())
		a.log.Warn("afspelen starten mislukt", "item", body.ItemID, "methode", d.Method, "err", err)
		writeError(w, http.StatusBadGateway, "afspelen kon niet worden gestart")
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

	tok := bearerToken(r)
	subs := []subtitleJSON{}
	for _, st := range file.Info.Subtitles {
		if st.Image {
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

func (a *API) deviceFailures(ctx context.Context, deviceID int64) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT signature FROM play_failures WHERE device_id = ? AND count > 0`, deviceID)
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
func failureSignatures(rec *playRecord, stage string) []string {
	var out []string
	d := rec.decision
	if stage == "" || stage == "video" {
		switch {
		case d.VideoCopy:
			out = append(out, play.VideoSignature(rec.info.Video))
		case d.VideoCodec == "hevc":
			out = append(out, "video-hevc")
		}
	}
	if stage == "" || stage == "audio" {
		i := slices.IndexFunc(rec.info.Audio, func(x probe.Audio) bool { return x.Index == d.AudioIndex })
		switch {
		case d.AudioCodec == "copy" && i >= 0:
			out = append(out, play.AudioSignature(rec.info.Audio[i]))
		case d.AudioCodec == "eac3":
			out = append(out, "audio-eac3")
		}
	}
	return out
}

// playFailed: POST /api/v1/play/{session}/failed {stage: "video"|"audio"}
// onthoudt voor dit apparaat wat niet werkte, zodat het volgende verzoek
// een zwaardere stap kiest.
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
	for _, sig := range failureSignatures(rec, body.Stage) {
		if _, err := a.db.ExecContext(r.Context(), `INSERT INTO play_failures(device_id, signature, count) VALUES(?, ?, 1)
			ON CONFLICT(device_id, signature) DO UPDATE SET count = count + 1`, rec.deviceID, sig); err != nil {
			a.internal(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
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

// subtitles: GET /api/v1/subtitles/{fileId}/{index}.vtt?t=<sessietoken>
// zet een tekstondertitelspoor om naar WebVTT.
func (a *API) subtitles(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.urlIdentity(w, r, r.URL.Query().Get("t")); !ok {
		return
	}
	fileID, err := strconv.ParseInt(r.PathValue("fileId"), 10, 64)
	idxStr, isVTT := strings.CutSuffix(r.PathValue("name"), ".vtt")
	index, err2 := strconv.Atoi(idxStr)
	if err != nil || err2 != nil || !isVTT {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden")
		return
	}
	f, err := a.catalog.FileByID(r.Context(), fileID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && f.Problem != "") {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	i := slices.IndexFunc(f.Info.Subtitles, func(s probe.Subtitle) bool { return s.Index == index && !s.Image })
	if i < 0 {
		writeError(w, http.StatusNotFound, "ondertitel niet gevonden (of het is een beeld-ondertitel)")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), subtitleTimeout)
	defer cancel()
	var buf bytes.Buffer
	if err := a.cfg.Subtitles(ctx, f.Path, index, &limitWriter{w: &buf, n: maxSubtitleSize}); err != nil {
		a.log.Warn("ondertitel omzetten mislukt", "bestand", fileID, "spoor", index, "err", err)
		writeError(w, http.StatusBadGateway, "ondertitel kon niet worden omgezet")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Write(buf.Bytes())
}

type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.w.Len()+len(p) > l.n {
		return 0, errors.New("ondertitel te groot")
	}
	return l.w.Write(p)
}
