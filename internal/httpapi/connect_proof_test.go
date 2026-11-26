package httpapi

import (
	"errors"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/connect"
)

const proofNonce = "AAAAAAAAAAAAAAAAAAAAAA"

// Connect's check of the public address: no login, the signature only.
func TestConnectProof(t *testing.T) {
	e := newGuardEnv(t)
	w := e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil, withHost("abc.s.yomi.watch:8098"))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]any](t, w)
	if len(got) != 1 || got["signature"] != "sig-"+proofNonce {
		t.Fatalf("body %v", got)
	}
	if len(e.connect.proofs) != 1 || e.connect.proofs[0] != proofNonce {
		t.Fatalf("proofs %v", e.connect.proofs)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control %q", cc)
	}
}

func TestConnectProofErrors(t *testing.T) {
	e := newGuardEnv(t)
	e.connect.proofErr = errors.New("invalid nonce")
	w := e.do(e.tv, "GET", "/api/v1/connect-proof?nonce=x", nil)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, apierr.CodeInvalidQuery)

	e.connect.proofErr = connect.ErrNotRegistered
	w = e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, apierr.CodeNotFound)

	w = e.do(e.tv, "POST", "/api/v1/connect-proof?nonce="+proofNonce, nil)
	if w.Code == http.StatusOK {
		t.Fatalf("POST answered 200")
	}
}

// Without Yomi Connect the route does not exist.
func TestConnectProofWithoutConnect(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Connect = nil })
	w := e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil)
	wantStatus(t, w, http.StatusNotFound)
}

// Limited per client IP, so it cannot be used to make the server sign in bulk.
func TestConnectProofRateLimited(t *testing.T) {
	e := newGuardEnv(t)
	for i := range proofLimit {
		w := e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil, withRemote("192.168.1.50:1"))
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	w := e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil, withRemote("192.168.1.50:1"))
	wantStatus(t, w, http.StatusTooManyRequests)
	wantError(t, w, apierr.CodeRateLimited)
	// Another client is not affected.
	w = e.do(e.tv, "GET", "/api/v1/connect-proof?nonce="+proofNonce, nil, withRemote("192.168.1.51:1"))
	wantStatus(t, w, http.StatusOK)
}
