package httpapi

import (
	"errors"
	"net/http"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/connect"
)

// proofLimit is the number of proof requests per client (clientKey) per
// minute. Connect checks a server at most 10 times an hour.
const proofLimit = 30

// connectProof: GET /api/v1/connect-proof?nonce=<nonce>, Yomi Connect's
// check that the public address is this server before it publishes the
// name there. No login: it answers only the signature over the server id
// and Connect's nonce (protocol.ProofResponse), nothing about users, and
// the signature is domain-separated so it never works as a request to
// Connect.
func (a *API) connectProof(w http.ResponseWriter, r *http.Request) {
	if !a.proofLimit.hit(clientKey(a.tvClientIP(r)), proofLimit, a.now()) {
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, "too many requests, try again in a minute")
		return
	}
	if a.cfg.Connect == nil {
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not found")
		return
	}
	sig, err := a.cfg.Connect.Proof(r.URL.Query().Get("nonce"))
	switch {
	case errors.Is(err, connect.ErrNotRegistered):
		writeError(w, http.StatusNotFound, apierr.CodeNotFound, "not registered with Yomi Connect")
	case err != nil:
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidQuery, "nonce must be 16 to 64 base64url characters")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, protocol.ProofResponse{Signature: sig})
	}
}
