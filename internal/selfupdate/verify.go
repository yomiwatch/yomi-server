package selfupdate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// ErrNoKeys: this binary carries no public keys, so it cannot check a
// release and must not install one.
var ErrNoKeys = errors.New("this build cannot verify updates (it has no release signing keys)")

// Verify checks that sig (SHA256SUMS.sig: the base64 of a raw ed25519
// signature, one line) signs exactly the bytes of sums with one of keys
// (base64 ed25519 public keys). A malformed key is skipped; it never
// verifies anything.
func Verify(sums, sig []byte, keys []string) error {
	if len(keys) == 0 {
		return ErrNoKeys
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("SHA256SUMS.sig is not a valid signature")
	}
	for _, k := range keys {
		pub, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(k))
		if err != nil || len(pub) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pub), sums, raw) {
			return nil
		}
	}
	return errors.New("the signature of SHA256SUMS does not match any key built into this Yomi")
}

// Checksum checks that sums (sha256sum output) lists name exactly once and
// that its SHA-256 matches data.
func Checksum(sums []byte, name string, data []byte) error {
	var want []byte
	n := 0
	for _, line := range bytes.Split(sums, []byte("\n")) {
		hexSum, file, ok := strings.Cut(strings.TrimRight(string(line), "\r"), " ")
		if !ok {
			continue
		}
		// "<hex>  <name>" (text mode) or "<hex> *<name>" (binary mode).
		file = strings.TrimPrefix(strings.TrimPrefix(file, " "), "*")
		if file != name {
			continue
		}
		n++
		want, _ = hex.DecodeString(hexSum)
	}
	if n != 1 {
		return fmt.Errorf("SHA256SUMS lists %s %d times, want once", name, n)
	}
	got := sha256.Sum256(data)
	if len(want) != len(got) || subtle.ConstantTimeCompare(want, got[:]) != 1 {
		return fmt.Errorf("checksum of %s does not match SHA256SUMS", name)
	}
	return nil
}
