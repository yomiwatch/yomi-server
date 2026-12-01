package selfupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func testKey(t *testing.T) (pub string, priv ed25519.PrivateKey) {
	t.Helper()
	p, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(p), k
}

func sign(priv ed25519.PrivateKey, b []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b)) + "\n")
}

func TestVerifyGoodSignature(t *testing.T) {
	pub, priv := testKey(t)
	other, _ := testKey(t)
	sums := []byte("abc  yomi-server_1.0.0_linux_amd64.tar.gz\n")
	if err := Verify(sums, sign(priv, sums), []string{other, pub}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestVerifyWrongKey(t *testing.T) {
	_, priv := testKey(t)
	other, _ := testKey(t)
	sums := []byte("abc  x.tar.gz\n")
	if err := Verify(sums, sign(priv, sums), []string{other}); err == nil {
		t.Fatal("Verify with a key that did not sign: want an error")
	}
}

func TestVerifyNoKeys(t *testing.T) {
	_, priv := testKey(t)
	sums := []byte("abc  x.tar.gz\n")
	err := Verify(sums, sign(priv, sums), nil)
	if err == nil || !strings.Contains(err.Error(), "cannot verify updates") {
		t.Fatalf("Verify without keys = %v, want \"cannot verify updates\"", err)
	}
}

func TestVerifyTampered(t *testing.T) {
	pub, priv := testKey(t)
	sums := []byte("abc  x.tar.gz\n")
	sig := sign(priv, sums)
	if err := Verify([]byte("abd  x.tar.gz\n"), sig, []string{pub}); err == nil {
		t.Fatal("Verify of changed SHA256SUMS: want an error")
	}
	for _, bad := range [][]byte{nil, []byte("not base64!"), []byte(base64.StdEncoding.EncodeToString([]byte("short")))} {
		if err := Verify(sums, bad, []string{pub}); err == nil {
			t.Fatalf("Verify with signature %q: want an error", bad)
		}
	}
	// A malformed key never verifies, and does not stop a good one.
	if err := Verify(sums, sig, []string{"bad key", pub}); err != nil {
		t.Fatalf("Verify with a bad key before the good one: %v", err)
	}
}

func sumLine(name string, data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]) + "  " + name + "\n"
}

func TestChecksumMatch(t *testing.T) {
	data := []byte("tarball bytes")
	sums := []byte(sumLine("other.tar.gz", []byte("x")) + sumLine("yomi.tar.gz", data))
	if err := Checksum(sums, "yomi.tar.gz", data); err != nil {
		t.Fatalf("Checksum: %v", err)
	}
	// sha256sum's binary mode marks the name with "*".
	if err := Checksum([]byte(strings.Replace(string(sums), "  yomi", " *yomi", 1)), "yomi.tar.gz", data); err != nil {
		t.Fatalf("Checksum with *name: %v", err)
	}
}

func TestChecksumMismatch(t *testing.T) {
	data := []byte("tarball bytes")
	sums := []byte(sumLine("yomi.tar.gz", data))
	if err := Checksum(sums, "yomi.tar.gz", []byte("tarball bytez")); err == nil {
		t.Fatal("Checksum of other bytes: want an error")
	}
	if err := Checksum(sums, "missing.tar.gz", data); err == nil {
		t.Fatal("Checksum of a name not listed: want an error")
	}
	if err := Checksum(sums, "omi.tar.gz", data); err == nil {
		t.Fatal("Checksum of a name that only matches partly: want an error")
	}
	twice := []byte(sumLine("yomi.tar.gz", data) + sumLine("yomi.tar.gz", []byte("other")))
	if err := Checksum(twice, "yomi.tar.gz", data); err == nil {
		t.Fatal("Checksum of a name listed twice: want an error")
	}
}
