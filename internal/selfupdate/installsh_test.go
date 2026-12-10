package selfupdate

import (
	"encoding/base64"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ed25519SPKIPrefix is the DER of an ed25519 SubjectPublicKeyInfo before
// the 32 key bytes.
var ed25519SPKIPrefix = []byte{0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00}

// deploy/install.sh checks a release's signature with the same keys as
// "yomi-server update", written as PEM public keys.
func TestInstallScriptHasTheReleaseKeys(t *testing.T) {
	script, err := os.ReadFile("../../deploy/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^SIGNING_KEYS="([^"]*)"`).FindSubmatch(script)
	if m == nil {
		t.Fatal("no SIGNING_KEYS in install.sh")
	}
	var got []string
	for _, pem := range strings.Fields(string(m[1])) {
		der, err := base64.StdEncoding.Strict().DecodeString(pem)
		if err != nil || len(der) != len(ed25519SPKIPrefix)+32 || !slices.Equal(der[:len(ed25519SPKIPrefix)], ed25519SPKIPrefix) {
			t.Fatalf("%s is not an ed25519 public key (%v)", pem, err)
		}
		got = append(got, base64.StdEncoding.EncodeToString(der[len(ed25519SPKIPrefix):]))
	}
	if !slices.Equal(got, PublicKeys) {
		t.Fatalf("install.sh keys %v, want PublicKeys %v", got, PublicKeys)
	}
}
