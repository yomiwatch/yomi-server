package httpapi

import (
	"context"
	"sync"

	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

// Viewers outside the home (part 5): a remote play request gets a quality
// step that fits what is left of the home's upload and the viewer's own
// connection. Local requests take none of these steps.
const (
	// remoteShare is the part of the upload (and of the viewer's measured
	// speed) remote streams may use; the rest is for the household's own
	// internet use and protocol overhead (C7, C9).
	remoteShare = 0.8
	// maxBandwidthHint clamps the viewer's bandwidthKbps (kbit/s, C9).
	maxBandwidthHint = 1_000_000
)

// remoteHold is what a remote start in progress reserves, or what a
// device's running remote session uses.
type remoteHold struct {
	kbps  int
	video bool // a video transcode (takes a transcode slot)
}

// qualityJSON is a limited session's step: the output height and what it
// uses in kbit/s (video + audio).
type qualityJSON struct {
	Height int `json:"height"`
	Kbps   int `json:"kbps"`
}

// qualityOf is d's step, nil unless d is limited (transcoded to a step, C14).
func qualityOf(d play.Decision) *qualityJSON {
	if d.VideoKbps <= 0 {
		return nil
	}
	return &qualityJSON{Height: d.OutHeight, Kbps: d.VideoKbps + play.AudioKbps(d)}
}

// remoteUse is, per other device, what its remote session uses: its
// reservation while it starts, else its alive remote sessions (a paused one
// keeps its share until the player reaps it; a stopped or reaped one counts
// no longer, C8). A video transcode holds a slot only while its ffmpeg
// runs, as the player counts slots (a finished one keeps its share). The
// device's own earlier session does not count: it is replaced. a.remoteMu
// is held by the caller.
func (a *API) remoteUse(deviceID int64) map[int64]remoteHold {
	a.mu.Lock()
	var recs []*playRecord
	for _, rec := range a.plays {
		if rec.remote && rec.deviceID != deviceID {
			recs = append(recs, rec)
		}
	}
	a.mu.Unlock()
	use := map[int64]remoteHold{}
	for _, rec := range recs {
		if !a.cfg.Player.Alive(rec.sessionID) {
			continue
		}
		h := use[rec.deviceID]
		h.kbps += rec.kbps
		h.video = h.video || rec.decision.Method == "video" && a.cfg.Player.Running(rec.sessionID)
		use[rec.deviceID] = h
	}
	// A start in progress: its reservation stands for the device (it
	// replaces the device's earlier session, and once its record is stored
	// the two would count twice).
	for dev, h := range a.remoteReserved {
		if dev != deviceID {
			use[dev] = h
		}
	}
	return use
}

// remoteLimit is what a new remote session of deviceID may use, in kbit/s
// (C7–C9): the upload budget minus the other devices' share, and 80 % of
// the viewer's own measured speed, each only when known. 0 = no limit (no
// upload set and no hint), else at least play.MinLimitedKbps: a newcomer is
// never refused for bandwidth. a.remoteMu is held by the caller.
func (a *API) remoteLimit(ctx context.Context, deviceID int64, clientKbps int) int {
	limit, limited := 0, false
	if up := a.uploadMbps(ctx); up > 0 {
		left := int(float64(up*1000) * remoteShare)
		for _, h := range a.remoteUse(deviceID) {
			left -= h.kbps
		}
		limit, limited = left, true
	}
	if clientKbps > 0 {
		c := int(float64(min(clientKbps, maxBandwidthHint)) * remoteShare)
		if !limited || c < limit {
			limit = c
		}
		limited = true
	}
	if !limited {
		return 0
	}
	return max(limit, play.MinLimitedKbps)
}

// remoteVideoSlotsFull reports whether the other devices' remote video
// transcodes (alive or starting) take max(1, MaxTranscodes−1) slots: one
// stays free for the home, unless there is only one (C10, D3). It applies
// with or without an upload set. a.remoteMu is held by the caller.
func (a *API) remoteVideoSlotsFull(ctx context.Context, deviceID int64) bool {
	n, _ := a.effectiveMaxTranscodes(ctx)
	busy := 0
	for _, h := range a.remoteUse(deviceID) {
		if h.video {
			busy++
		}
	}
	return busy >= max(1, n-1)
}

// reserveRemote holds kbps (and a transcode slot when video) for deviceID
// until release: after the record is stored, or on failure. A device starts
// one session at a time (playLocks), so a new reservation of the same
// device replaces its earlier one. a.remoteMu is held by the caller;
// release takes it and may be called more than once.
func (a *API) reserveRemote(deviceID int64, kbps int, video bool) (release func()) {
	if a.remoteReserved == nil {
		a.remoteReserved = map[int64]remoteHold{}
	}
	a.remoteReserved[deviceID] = remoteHold{kbps: kbps, video: video}
	var once sync.Once
	return func() {
		once.Do(func() {
			a.remoteMu.Lock()
			delete(a.remoteReserved, deviceID)
			a.remoteMu.Unlock()
		})
	}
}

// decideRemote decides a remote request: limit, decision and reservation
// under one a.remoteMu, so two remote starts at the same moment cannot
// both take the same remainder (C8). req.MaxKbps is set, so a heavier-step
// retry is decided with the same limit. busy: the decision needs a video
// transcode and the remote slots are taken (release is nil then). A video
// transcode while that is switched off reserves nothing: the caller
// refuses it.
func (a *API) decideRemote(ctx context.Context, deviceID int64, info probe.Info, caps play.Capabilities,
	req *play.Request, failures []string, clientKbps int) (d play.Decision, release func(), busy bool) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	req.MaxKbps = a.remoteLimit(ctx, deviceID, clientKbps)
	d = play.Decide(info, caps, *req, failures)
	video := d.Method == "video"
	if video && !a.transcodeVideo(ctx) {
		return d, func() {}, false
	}
	if video && a.remoteVideoSlotsFull(ctx, deviceID) {
		return d, nil, true
	}
	return d, a.reserveRemote(deviceID, play.EstimatedKbps(d, info), video), false
}

// rereserveRemote replaces deviceID's reservation for the heavier-step
// retry d. false: d needs a video transcode the first decision did not,
// and the remote slots are taken.
func (a *API) rereserveRemote(ctx context.Context, deviceID int64, first, d play.Decision, info probe.Info) bool {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	video := d.Method == "video"
	if video && first.Method != "video" && a.remoteVideoSlotsFull(ctx, deviceID) {
		return false
	}
	a.reserveRemote(deviceID, play.EstimatedKbps(d, info), video) // the first release frees it
	return true
}
