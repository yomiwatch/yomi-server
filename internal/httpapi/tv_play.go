package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

const (
	readyTimeout  = 15 * time.Second
	playRecordTTL = 12 * time.Hour // well over any film's length; sessions themselves stop after 60 s of silence
)

// playRecord ties an HLS session to the device and profile that started
// it; only they may report failures and stop it. The stream and subtitle
// URLs carry key instead of the session token (HLS players send no
// headers): a URL that ends up in a proxy log or cache is only good for
// this session and dies with it.
type playRecord struct {
	sessionID string
	key       string
	deviceID  int64
	profileID int64
	itemID    int64
	fileID    int64
	decision  play.Decision
	info      probe.Info
	started   time.Time
	reported  map[string]bool // signatures this session already reported (under API.mu)
	// remote: started by a viewer outside the home; kbps is what it uses
	// (play.EstimatedKbps), counted against the upload (quality.go). Set
	// also without an upload setting, so setting one counts it at once.
	remote bool
	kbps   int
	// trailer: the title's trailer file (fileID is a trailers row): no
	// subtitles, and a failure says nothing about the device.
	trailer bool
}

// notReadyError: the session started but ffmpeg exited with an error
// before delivering a playlist. That is a definite failure of this
// decision on this file.
type notReadyError struct{ err error }

func (e notReadyError) Error() string { return "session not ready: " + e.err.Error() }

// readyTimeoutError: ffmpeg did not deliver a playlist in time (or the
// request was cancelled). ffmpeg may just be slow, so this is not a
// definite failure: no retry with a heavier step and nothing recorded.
type readyTimeoutError struct{ err error }

func (e readyTimeoutError) Error() string { return "session not ready in time: " + e.err.Error() }

// startReady starts a session and waits for the playlist; if that fails,
// the session is stopped and the error is a readyTimeoutError (WaitReady
// returned a context error) or a notReadyError (ffmpeg exited first).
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
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, readyTimeoutError{err}
		}
		return nil, notReadyError{err}
	}
	return s, nil
}

type decisionJSON struct {
	Method        string         `json:"method"`
	VideoCodec    string         `json:"videoCodec"`
	AudioCodec    string         `json:"audioCodec"`
	AudioIndex    int            `json:"audioIndex"`
	AudioChannels int            `json:"audioChannels"`
	Subtitle      string         `json:"subtitle"`
	SubtitleIndex int            `json:"subtitleIndex"`
	Warnings      []play.Warning `json:"warnings"`
	// Quality is the step of a limited session (outside the home), null
	// when the stream is not limited (C14).
	Quality *qualityJSON `json:"quality"`
}

type subtitleJSON struct {
	Index    int    `json:"index"`
	Language string `json:"language"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url"`
}

// startPlay: POST /api/v1/play {itemId, startSeconds, audioIndex, subtitleIndex,
// bandwidthKbps} → {sessionId, playlistUrl, startSeconds, actualStartSeconds,
// durationS, decision, subtitles}.
//
// Outside the home (isRemote) the decision gets a bitrate limit: what is
// left of 80 % of the upload setting after the other remote sessions, and
// 80 % of the viewer's measured bandwidthKbps (each when known; neither =
// no limit). Remote video transcodes leave one transcode slot for the home.
// A local request ignores both (quality.go).
//
// Seeking: ffmpeg seeks with -ss before -i, so the stream starts around
// media time 0. A video transcode starts exactly at startSeconds; when the
// video is copied (remux, audio transcode) the stream starts around the
// keyframe ffmpeg lands on, usually the one before startSeconds (see
// actualStart). The response echoes startSeconds and returns the real start as
// actualStartSeconds; the app adds it to the player's time (stream time
// 0 = actualStartSeconds). Seeking outside the part already made: the app
// stops the session (DELETE) and requests a new one with startSeconds.
// playlistUrl and subtitle URLs are relative to the API base and contain a
// key of this session (not the session token), because HLS players send no
// headers. subtitles only holds text tracks; their cues are in media time,
// so the app subtracts actualStartSeconds. If a text track is chosen, its conversion
// starts right away in the background.
// A new request first stops the previous sessions of the same device, of
// any profile (a TV plays one thing at a time); requests of one device
// start one after the other.
// denyPlay answers a play request the profile may not make: a title of a
// library the household does not have does not exist for it (404); other
// titles are above the age limit (403).
func (a *API) denyPlay(ctx context.Context, w http.ResponseWriter, profileID, itemID int64) {
	if in, err := a.catalog.InLibrary(ctx, profileID, itemID); err != nil {
		a.internal(w, err)
		return
	} else if !in {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found or has no playable file")
		return
	}
	writeError(w, http.StatusForbidden, apierr.CodeAgeRestricted, "this title is not available for this profile")
}

func (a *API) startPlay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dev, _ := auth.DeviceFromContext(ctx)
	prof, _ := auth.ProfileFromContext(ctx)
	var body struct {
		ItemID        int64           `json:"itemId"`
		StartSeconds  float64         `json:"startSeconds"`
		AudioIndex    json.RawMessage `json:"audioIndex"`    // absent: the server resolves; null: the file's default
		SubtitleIndex json.RawMessage `json:"subtitleIndex"` // absent: the server resolves; null or -1: none
		BandwidthKbps *int            `json:"bandwidthKbps"` // the viewer's measured speed; only used outside the home
		Trailer       bool            `json:"trailer"`       // the title's trailer file instead of the title
	}
	if !decode(w, r, &body) {
		return
	}
	if math.IsNaN(body.StartSeconds) || math.IsInf(body.StartSeconds, 0) || body.StartSeconds < 0 {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidStartPosition, "invalid start position")
		return
	}
	var file catalog.File
	var err error
	if body.Trailer {
		file, err = a.catalog.TrailerFile(ctx, body.ItemID)
		if errors.Is(err, catalog.ErrNotFound) || err == nil && !a.trailersOn(ctx) {
			writeError(w, http.StatusNotFound, apierr.CodeTrailerUnavailable, "this title has no trailer file")
			return
		}
	} else {
		file, err = a.catalog.PlayableFile(ctx, body.ItemID)
	}
	if errors.Is(err, catalog.ErrNotFound) {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found or has no playable file")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if ok, err := a.catalog.Allowed(ctx, prof.ID, body.ItemID); err != nil {
		a.internal(w, err)
		return
	} else if !ok {
		a.denyPlay(ctx, w, prof.ID, body.ItemID)
		return
	}
	if file.Problem != "" || file.Info.Video.Codec == "" {
		writeError(w, http.StatusConflict, apierr.CodeFileUnreadable, "this file cannot be played: it could not be read properly")
		return
	}

	req := play.Request{AudioIndex: -1, SubtitleIndex: -1}
	var external []catalog.ExternalTrack
	if !body.Trailer { // a trailer plays its own default audio, without subtitles
		if external, err = a.externalTracks(ctx, file); err != nil {
			a.internal(w, err)
			return
		}
	}
	for _, x := range external {
		req.ExternalSubtitles = append(req.ExternalSubtitles, x.Track.Index)
	}
	audioSet, audioIdx, ok := trackIndexField(body.AudioIndex, 0)
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidTrackIndex, "audioIndex must be a track index or null")
		return
	}
	subSet, subIdx, ok := trackIndexField(body.SubtitleIndex, -1)
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidTrackIndex, "subtitleIndex must be a track index, -1 or null")
		return
	}
	// Left out: what the title detail shows as "tracks" for this profile.
	if !body.Trailer && (body.AudioIndex == nil || body.SubtitleIndex == nil) {
		audio, embedded := catalog.Tracks(file.Info)
		for _, x := range external {
			embedded = append(embedded, x.Track)
		}
		t, err := a.resolveTracks(ctx, prof.ID, body.ItemID, audio, embedded)
		if err != nil {
			a.internal(w, err)
			return
		}
		if body.AudioIndex == nil {
			req.AudioIndex = t.AudioIndex
		}
		if body.SubtitleIndex == nil && t.SubtitleIndex != nil {
			req.SubtitleIndex = *t.SubtitleIndex
		}
	}
	if audioSet {
		req.AudioIndex = audioIdx
	}
	if subSet {
		req.SubtitleIndex = subIdx
	}
	hwInfo := a.currentHardware()
	if a.setting(ctx, settingHardwareMode) == "cpu" {
		hwInfo = hw.Hardware{Kind: "cpu", H264: true}
	}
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
	// One start at a time per device, and each start replaces the device's
	// previous session: parallel requests cannot pile up ffmpeg processes.
	unlock, err := a.playLocks.lock(ctx, dev.ID)
	if err != nil {
		return // the client gave up
	}
	defer unlock()
	a.stopSessionsOf(dev.ID)

	remote := a.isRemote(r)
	release := func() {}
	var d play.Decision
	if !remote {
		d = play.Decide(file.Info, caps, req, failures)
	} else {
		hint := 0
		if body.BandwidthKbps != nil {
			hint = *body.BandwidthKbps
		}
		var busy bool
		d, release, busy = a.decideRemote(ctx, dev.ID, file.Info, caps, &req, failures, hint)
		if busy {
			writeError(w, http.StatusServiceUnavailable, apierr.CodeTranscoderBusy,
				"no transcode slot free for viewers outside the home; one is kept for the home")
			return
		}
	}
	defer release() // every error path; on success right after the record is stored
	transcodeVideo := a.transcodeVideo(ctx)
	if d.Method == "video" && !transcodeVideo {
		writeTranscodingOff(w)
		return
	}

	// Where the source keyframe is, looked up while ffmpeg starts.
	// Only needed when the video is copied (a retry only gets heavier).
	var srcKey <-chan keyframeResult
	if d.VideoCopy {
		srcKey = a.lookupSourceKeyframe(ctx, file.Path, body.StartSeconds)
	}
	s, err := a.startReady(ctx, file.Path, d, body.StartSeconds, hwInfo)
	var nr notReadyError
	var timeout readyTimeoutError
	if errors.As(err, &nr) && play.GPUDecodes(d, hwInfo) {
		// Decoding on the GPU failed for this file: the same step once more
		// with the CPU decoding. Not a failure of the device.
		a.log.Warn("decoding on the GPU failed; decoding on the CPU", "item", body.ItemID, "err", nr.err)
		d.NoGPUDecode = true
		s, err = a.startReady(ctx, file.Path, d, body.StartSeconds, hwInfo)
	}
	if errors.As(err, &nr) {
		a.log.Warn("starting playback failed", "item", body.ItemID, "method", d.Method, "err", nr.err)
		// ffmpeg failed on the server: one new attempt with the next heavier
		// step. If that works, the failure is certain and the step is
		// remembered for this device (count 2). If that fails too, the file
		// is to blame and nothing is remembered.
		if sig := serverFailureSignature(d, file.Info); sig != "" {
			d2 := play.Decide(file.Info, caps, req, append(slices.Clone(failures), sig))
			d2.NoGPUDecode = d.NoGPUDecode
			if d2.Method != d.Method || d2.VideoCodec != d.VideoCodec || d2.AudioCodec != d.AudioCodec {
				if d2.Method == "video" && !transcodeVideo {
					err = errTranscodingOff
				} else if remote && !a.rereserveRemote(ctx, dev.ID, d, d2, file.Info) {
					err = play.ErrBusy
				} else {
					s, err = a.startReady(ctx, file.Path, d2, body.StartSeconds, hwInfo)
				}
				if err == nil {
					d = d2
					if body.Trailer {
						// A trailer says nothing about the device: not remembered.
					} else if rerr := a.recordFailure(ctx, dev.ID, sig, true); rerr != nil {
						a.log.Warn("storing playback failure failed", "err", rerr)
					}
				} else if errors.As(err, &nr) {
					a.log.Warn("heavier playback step failed too", "item", body.ItemID, "method", d2.Method, "err", nr.err)
				}
			}
		}
	}
	switch {
	case errors.Is(err, errTranscodingOff):
		writeTranscodingOff(w)
		return
	case errors.Is(err, play.ErrBusy), errors.Is(err, play.ErrTooManySessions):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeTranscoderBusy, err.Error())
		return
	case errors.Is(err, play.ErrNoSpace):
		writeError(w, http.StatusInsufficientStorage, apierr.CodeTranscodeDirFull, err.Error())
		return
	case errors.As(err, &nr):
		writeError(w, http.StatusBadGateway, apierr.CodeFFmpegFailed, "playback could not be started: ffmpeg reported an error for this file")
		return
	case errors.As(err, &timeout):
		a.log.Warn("playback not ready in time", "item", body.ItemID, "method", d.Method, "err", timeout.err)
		writeError(w, http.StatusBadGateway, apierr.CodeStreamNotReady, "the stream was not ready in time; try again")
		return
	case err != nil:
		a.internal(w, fmt.Errorf("start session: %w", err))
		return
	}

	key, err := newStreamKey()
	if err != nil {
		a.cfg.Player.Stop(s.SessionID())
		a.internal(w, err)
		return
	}
	rec := &playRecord{sessionID: s.SessionID(), key: key, deviceID: dev.ID, profileID: prof.ID, itemID: body.ItemID,
		fileID: file.ID, decision: d, info: file.Info, started: a.now(), remote: remote, trailer: body.Trailer}
	if remote {
		rec.kbps = play.EstimatedKbps(d, file.Info)
	}
	a.mu.Lock()
	for id, old := range a.plays {
		if a.now().Sub(old.started) > playRecordTTL {
			delete(a.plays, id)
		}
	}
	a.plays[rec.sessionID] = rec
	a.mu.Unlock()
	release()
	// The age limit or rating may have changed while the session started,
	// after the check above and before the record was visible to
	// stopDisallowedPlays: check again now that it is.
	if ok, err := a.catalog.Allowed(ctx, prof.ID, body.ItemID); err != nil || !ok {
		a.cfg.Player.Stop(rec.sessionID)
		a.forget(rec.sessionID)
		if err != nil {
			a.internal(w, err)
		} else {
			a.denyPlay(ctx, w, prof.ID, body.ItemID)
		}
		return
	}

	if d.Subtitle == "vtt" && !body.Trailer {
		src, idx, _ := subtitleSource(file, external, d.SubtitleIndex)
		a.startSubtitle(file.ID, d.SubtitleIndex, src, idx, rec.sessionID)
	}

	base := "/api/v1/stream/" + rec.key + "/" + rec.sessionID + "/"
	subs := []subtitleJSON{}
	for _, st := range file.Info.Subtitles {
		if !isTextTrack(st) || body.Trailer {
			continue
		}
		subs = append(subs, subtitleJSON{Index: st.Index, Language: st.Language, Title: st.Title,
			URL: fmt.Sprintf("%ssubtitles/%d.vtt", base, st.Index)})
	}
	for _, x := range external {
		subs = append(subs, subtitleJSON{Index: x.Track.Index, Language: x.Track.Language, Title: x.Track.Title,
			URL: fmt.Sprintf("%ssubtitles/%d.vtt", base, x.Track.Index)})
	}
	warnings := d.Warnings
	if warnings == nil {
		warnings = []play.Warning{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId":          rec.sessionID,
		"playlistUrl":        base + "index.m3u8",
		"startSeconds":       body.StartSeconds,
		"actualStartSeconds": a.actualStart(ctx, s, d, body.StartSeconds, srcKey),
		"durationS":          file.Info.DurationS,
		"decision": decisionJSON{Method: d.Method, VideoCodec: d.VideoCodec, AudioCodec: d.AudioCodec,
			AudioIndex: d.AudioIndex, AudioChannels: d.AudioChannels, Subtitle: d.Subtitle,
			SubtitleIndex: d.SubtitleIndex, Warnings: warnings, Quality: qualityOf(d)},
		"subtitles": subs,
	})
}

// startProbeTimeout bounds each start position lookup, so it never
// holds up playback for long.
const startProbeTimeout = 3 * time.Second

type keyframeResult struct {
	t   float64
	err error
}

// lookupSourceKeyframe starts looking up the source keyframe for startS in
// the background (bounded by startProbeTimeout). nil: nothing to look up.
func (a *API) lookupSourceKeyframe(ctx context.Context, path string, startS float64) <-chan keyframeResult {
	if startS <= 0 || a.cfg.StartProbe == nil {
		return nil
	}
	ch := make(chan keyframeResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, startProbeTimeout)
		defer cancel()
		t, err := a.cfg.StartProbe.SourceKeyframe(ctx, path, startS)
		ch <- keyframeResult{t, err}
	}()
	return ch
}

// actualStart returns the title time of stream time 0 of s: startS for a
// video transcode (ffmpeg decodes up to it), otherwise the source keyframe
// the stream starts with minus its stream time in the first segment (how
// ffmpeg shifts copied streams depends on the other streams and its
// version, so it is measured). If that cannot be determined, startS.
func (a *API) actualStart(ctx context.Context, s Stream, d play.Decision, startS float64, srcKey <-chan keyframeResult) float64 {
	if srcKey == nil || !d.VideoCopy {
		return startS
	}
	fail := func(err error) float64 {
		a.log.Warn("looking up where the stream starts failed; reporting the requested start", "startSeconds", startS, "err", err)
		return startS
	}
	var k keyframeResult
	select {
	case k = <-srcKey: // bounded by startProbeTimeout
	case <-ctx.Done():
		return startS
	}
	if k.err != nil {
		return fail(k.err)
	}
	initPath, ok1 := s.Path("init.mp4")
	segPath, ok2 := s.Path("seg0.m4s")
	if !ok1 || !ok2 {
		return fail(errors.New("no first segment"))
	}
	octx, cancel := context.WithTimeout(ctx, startProbeTimeout)
	defer cancel()
	out, err := a.cfg.StartProbe.OutputKeyframe(octx, initPath, segPath)
	if err != nil {
		return fail(err)
	}
	return max(k.t-out, 0)
}

// stopSessionsOf stops the running sessions of a device.
func (a *API) stopSessionsOf(deviceID int64) {
	a.mu.Lock()
	var stop []string
	for id, rec := range a.plays {
		if rec.deviceID == deviceID {
			stop = append(stop, id)
			delete(a.plays, id)
		}
	}
	a.mu.Unlock()
	for _, id := range stop {
		a.cfg.Player.Stop(id)
	}
}

// failureThreshold: this many reports from the app are needed before a
// signature counts; one report can be chance (network, app). Failures the
// server sees itself get this value right away.
const failureThreshold = 2

// failureExpiry: a signature stops counting this long after its last
// report, so playback tries the best way again (a problem that was chance,
// or fixed by an update of the app or the server, does not stay forever).
// A report after that starts counting from one again.
const failureExpiry = 30 * 24 * time.Hour

// failureCutoff is the last_failed at or before which a failure has expired.
func (a *API) failureCutoff() int64 { return a.now().Add(-failureExpiry).Unix() }

func (a *API) deviceFailures(ctx context.Context, deviceID int64) ([]string, error) {
	rows, err := a.rd.QueryContext(ctx, `SELECT signature FROM play_failures WHERE device_id = ? AND count >= ? AND last_failed > ?`,
		deviceID, failureThreshold, a.failureCutoff())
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

// record returns the session if it belongs to this device and profile.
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
		writeError(w, http.StatusNotFound, apierr.CodeSessionNotFound, "playback session not found")
	}
	return rec
}

// failureSignatures returns the signatures of what the TV received
// unchanged (or as a heavy transcode) and so can fail. stage "" = video and
// audio.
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

// serverFailureSignature picks one signature for an ffmpeg failure on the
// server: the lightest next step (first the HEVC encoder, falling back to
// H.264, then audio, then video), so one failure does not make everything
// heavier at once. "" = there is no heavier step.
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

// errTranscodingOff: the heavier step after a failed start would convert
// the video, and video transcoding is switched off.
var errTranscodingOff = errors.New("video transcoding is switched off")

// writeTranscodingOff refuses a play request that needs a video transcode
// while that is switched off (setting transcodeVideo).
func writeTranscodingOff(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, apierr.CodeTranscodingOff,
		"this file can only be played by converting the video, and video transcoding is switched off")
}

// recordFailure counts a failure for a device. A report from the app adds
// one; a failure the server saw itself is certain and gets failureThreshold
// right away.
func (a *API) recordFailure(ctx context.Context, deviceID int64, sig string, server bool) error {
	// An expired failure counts from nothing again (failureExpiry).
	cutoff := a.failureCutoff()
	q := `INSERT INTO play_failures(device_id, signature, count, last_failed) VALUES(?, ?, 1, ?)
		ON CONFLICT(device_id, signature) DO UPDATE SET
		count = CASE WHEN last_failed > ? THEN count + 1 ELSE 1 END, last_failed = excluded.last_failed`
	args := []any{deviceID, sig, a.now().Unix(), cutoff}
	if server {
		q = `INSERT INTO play_failures(device_id, signature, count, last_failed) VALUES(?, ?, ?, ?)
			ON CONFLICT(device_id, signature) DO UPDATE SET
			count = max(CASE WHEN last_failed > ? THEN count ELSE 0 END, excluded.count), last_failed = excluded.last_failed`
		args = []any{deviceID, sig, failureThreshold, a.now().Unix(), cutoff}
	}
	_, err := a.db.ExecContext(ctx, q, args...)
	return err
}

// playFailed: POST /api/v1/play/{session}/failed {stage: "video"|"audio"}
// remembers for this device what did not work. Without a stage the report
// counts against the audio when that was sent as it is (the lighter step),
// else against the video: one unclear error once put both on the list, and
// an AAC 7.1 track that the player refused made every HDR video of that
// device convert for good. A
// signature only counts from two reports on (from different sessions; a
// session counts once); after that the next request picks a heavier step.
// If there is no heavier step left (video already H.264, audio already
// transcoded), 409.
func (a *API) playFailed(w http.ResponseWriter, r *http.Request) {
	rec := a.ownRecord(w, r)
	if rec == nil {
		return
	}
	if rec.trailer {
		// A trailer's failure says nothing about the device's playback.
		writeError(w, http.StatusConflict, apierr.CodeNoHeavierStep, "no heavier playback step available")
		return
	}
	var body struct {
		Stage string `json:"stage"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Stage != "" && body.Stage != "video" && body.Stage != "audio" {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidStage, `stage must be "video" or "audio"`)
		return
	}
	sigs := failureSignatures(rec.decision, rec.info, body.Stage)
	if body.Stage == "" {
		if audio := failureSignatures(rec.decision, rec.info, "audio"); len(audio) > 0 {
			sigs = audio
		}
	}
	if len(sigs) == 0 {
		writeError(w, http.StatusConflict, apierr.CodeNoHeavierStep, "no heavier playback step available")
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

// keepalive: POST /api/v1/play/{session}/keepalive keeps a session alive.
// The app sends this every 30 s while the player is paused: a finished
// playlist (ENDLIST) is no longer fetched then, and a session without
// requests is reaped after 60 s (running) or 30 minutes (finished).
func (a *API) keepalive(w http.ResponseWriter, r *http.Request) {
	rec := a.ownRecord(w, r)
	if rec == nil {
		return
	}
	if !a.touchSession(rec.sessionID) {
		writeError(w, http.StatusNotFound, apierr.CodeSessionStopped, "playback session has stopped")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// touchSession marks a session as used; false if the player has already
// reaped it.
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

// newStreamKey returns the random key of a session's stream URLs.
func newStreamKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// streamRecord returns the session of a stream or subtitle URL
// ({token}/{session}) if the key matches, and marks the session as used;
// otherwise it answers 404 and returns nil. A stopped session's URLs no
// longer work.
func (a *API) streamRecord(w http.ResponseWriter, r *http.Request) *playRecord {
	sessionID, key := r.PathValue("session"), r.PathValue("token")
	a.mu.Lock()
	rec := a.plays[sessionID]
	a.mu.Unlock()
	if rec == nil || subtle.ConstantTimeCompare([]byte(rec.key), []byte(key)) != 1 {
		writeError(w, http.StatusNotFound, apierr.CodeSessionNotFound, "playback session not found")
		return nil
	}
	if !a.touchSession(sessionID) {
		writeError(w, http.StatusNotFound, apierr.CodeSessionStopped, "playback session has stopped")
		return nil
	}
	return rec
}

var streamTypes = map[string]string{
	".m3u8": "application/vnd.apple.mpegurl",
	".mp4":  "video/mp4",
	".m4s":  "video/iso.segment",
}

// stream: GET /api/v1/stream/{token}/{session}/{file} serves playlist and
// segments; {token} is the session's stream key (see playRecord). It is in
// the path: hls.js drops the query for segments that are relative to the
// playlist.
func (a *API) stream(w http.ResponseWriter, r *http.Request) {
	rec := a.streamRecord(w, r)
	if rec == nil {
		return
	}
	s, ok := a.cfg.Player.Get(rec.sessionID)
	if !ok {
		a.forget(rec.sessionID)
		writeError(w, http.StatusNotFound, apierr.CodeSessionStopped, "playback session has stopped")
		return
	}
	name := r.PathValue("file")
	p, ok := s.Path(name)
	ct := streamTypes[filepath.Ext(name)]
	if !ok || ct == "" {
		writeError(w, http.StatusNotFound, apierr.CodeStreamFileNotFound, "file not found")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeError(w, http.StatusNotFound, apierr.CodeStreamFileNotReady, "file not available (yet)")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		a.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	modTime := fi.ModTime()
	if ct == streamTypes[".m3u8"] {
		w.Header().Set("Cache-Control", "no-cache")
		// No Last-Modified, so never a 304: ffmpeg often adds segments
		// within the second of the first fetch, and Last-Modified has
		// one-second precision, so the player would keep a stale playlist
		// and stall at its end.
		modTime = time.Time{}
		b, err := io.ReadAll(f)
		if err != nil {
			a.internal(w, err)
			return
		}
		http.ServeContent(w, r, "", modTime, bytes.NewReader(playlistFromStart(b)))
		return
	} else {
		// Segments and init: never from a cache, or the client measures a
		// cache hit as throughput (part 5). Back-seeks download again.
		w.Header().Set("Cache-Control", "no-store")
	}
	http.ServeContent(w, r, "", modTime, f)
}

// playlistStart puts players at the start of the stream. The playlist grows while ffmpeg
// runs (EVENT, no ENDLIST yet), which AVPlayer treats as live: without it, it loads the end
// of what is there, and after the seek to the start its picture stands still and it is
// silent until playback reaches that point again.
const playlistStart = "#EXT-X-START:TIME-OFFSET=0,PRECISE=YES\n"

// playlistFromStart returns ffmpeg's playlist with playlistStart after its first line.
func playlistFromStart(b []byte) []byte {
	head, rest, ok := bytes.Cut(b, []byte("\n"))
	if !ok || !bytes.Equal(bytes.TrimSpace(head), []byte("#EXTM3U")) {
		return b
	}
	out := make([]byte, 0, len(b)+len(playlistStart))
	out = append(out, head...)
	out = append(out, '\n')
	out = append(out, playlistStart...)
	return append(out, rest...)
}

// keyedLock is a mutex per key (a device), whose waiters can give up.
type keyedLock struct {
	mu sync.Mutex
	m  map[int64]*keyedLockEntry
}

type keyedLockEntry struct {
	ch    chan struct{} // holds one value while locked
	users int           // holders and waiters (under keyedLock.mu)
}

// lock waits until key is free or ctx ends (then the error). unlock frees it.
func (l *keyedLock) lock(ctx context.Context, key int64) (unlock func(), err error) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[int64]*keyedLockEntry{}
	}
	e := l.m[key]
	if e == nil {
		e = &keyedLockEntry{ch: make(chan struct{}, 1)}
		l.m[key] = e
	}
	e.users++
	l.mu.Unlock()
	release := func() {
		l.mu.Lock()
		if e.users--; e.users == 0 {
			delete(l.m, key)
		}
		l.mu.Unlock()
	}
	select {
	case e.ch <- struct{}{}:
		return func() { <-e.ch; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

// trackIndexField reads a track index from the request. set is false for an
// absent field or null (the caller keeps its default for those; for null that
// is "as before": no pick); ok is false when the value is not a whole number
// (or below min).
func trackIndexField(raw json.RawMessage, min int) (set bool, idx int, ok bool) {
	if raw == nil || string(raw) == "null" {
		return false, 0, true
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil || n < min {
		return false, 0, false
	}
	return true, n, true
}
