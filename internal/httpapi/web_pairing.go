package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/connect"
)

const (
	claimPerMinute     = 5  // POST /web/devices/claim per user per minute, any outcome
	claimFailedPerHour = 10 // failed claims (the code was wrong) per user per hour
)

// webClaimDevice pairs a TV by its code into the signed-in user's own
// household; a profile-only user's TV is locked to their profile. Any
// signed-in user may, without a password confirmation (owner decision 17).
// A local code is approved here unless it is already approved (then it
// stays as it is); otherwise the code is claimed at Yomi Connect.
func (a *API) webClaimDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &body) {
		return
	}
	u := currentUser(r).user
	key := strconv.FormatInt(u.ID, 10)
	now := a.now()
	if !a.claimLimit.hit(key, claimPerMinute, now) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many pairing attempts, try again in a minute")
		return
	}
	// Counted now; refunded once the attempt turns out not to be a wrong code.
	if !a.claimFailLimit.hit(key, claimFailedPerHour, now) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many wrong pairing codes, try again later")
		return
	}
	refund := func() { a.claimFailLimit.refund(key, a.now()) }
	code, ok := protocol.NormalizeCode(body.Code)
	if !ok {
		writeError(w, http.StatusNotFound, apierr.CodePairingCodeUnknown, "unknown or expired pairing code")
		return
	}
	ctx := r.Context()
	target := auth.PairingTarget{HouseholdID: u.HouseholdID, ProfileID: u.ProfileID, UserID: u.ID}
	err := a.auth.ApprovePending(ctx, code, target)
	switch {
	case err == nil:
		refund()
		writeJSON(w, http.StatusOK, map[string]string{"source": "local"})
		return
	case errors.Is(err, auth.ErrCodeAlreadyApproved):
		writeError(w, http.StatusConflict, apierr.CodePairingCodeUsed, "pairing code already used")
		return
	case !errors.Is(err, auth.ErrCodeNotApprovable):
		refund()
		a.internal(w, err)
		return
	}
	if a.cfg.Connect == nil {
		writeError(w, http.StatusNotFound, apierr.CodePairingCodeUnknown, "unknown or expired pairing code")
		return
	}
	if err := a.cfg.Connect.Claim(ctx, code, target); err != nil {
		if !claimErrorAboutCode(err) {
			refund()
		}
		a.writeClaimError(w, err)
		return
	}
	refund()
	writeJSON(w, http.StatusOK, map[string]string{"source": "connect"})
}

// claimErrorAboutCode: Yomi Connect refused the code itself (unknown,
// expired or used), as opposed to Connect being unavailable or busy.
func claimErrorAboutCode(err error) bool {
	return errors.Is(err, connect.ErrCodeUnknown) || errors.Is(err, connect.ErrCodeExpired) || errors.Is(err, connect.ErrCodeUsed)
}
