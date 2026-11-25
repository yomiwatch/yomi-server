package httpapi

import (
	"testing"

	"github.com/yomiwatch/yomi-server/internal/auth"
)

// A code requested with a secret hash is only exchanged with the secret, so
// someone who saw the code on screen cannot take the TV's place.
func TestPairingCodeBoundToTV(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	w := e.do(e.tv, "POST", "/api/v1/devices/request",
		map[string]string{"deviceName": "Living room", "secretHash": auth.SecretHash("tv-secret")}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, 200)
	code := decodeBody[map[string]string](t, w)["code"]
	wantStatus(t, e.adminDo("POST", "/devices/claim", map[string]string{"code": code}), 200)

	for _, body := range []map[string]string{
		{"code": code},
		{"code": code, "secret": "guess"},
	} {
		w = e.do(e.tv, "POST", "/api/v1/devices/exchange", body, withRemote("10.9.9.8:1"))
		wantStatus(t, w, 400)
		wantError(t, w, "invalid_pairing_code")
	}
	w = e.do(e.tv, "POST", "/api/v1/devices/exchange",
		map[string]string{"code": code, "secret": "tv-secret"}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, 200)
	if tok := decodeBody[map[string]string](t, w)["deviceToken"]; tok == "" {
		t.Fatal("no device token")
	}
}

func TestPairingInvalidSecretHash(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.tv, "POST", "/api/v1/devices/request",
		map[string]string{"deviceName": "tv", "secretHash": "nope"}, withRemote("10.9.9.9:1"))
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_secret_hash")
}
