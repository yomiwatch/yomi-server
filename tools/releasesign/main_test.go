package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/selfupdate"
)

func TestReleaseSignRoundTrip(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-genkey"}, nil, &out, &errOut); code != 0 {
		t.Fatalf("-genkey exit %d: %s", code, errOut.String())
	}
	var priv, pub string
	for _, l := range strings.Split(out.String(), "\n") {
		if v, ok := strings.CutPrefix(l, "private: "); ok {
			priv = v
		}
		if v, ok := strings.CutPrefix(l, "public: "); ok {
			pub = v
		}
	}
	if priv == "" || pub == "" {
		t.Fatalf("-genkey output %q: want private: and public: lines", out.String())
	}

	file := filepath.Join(t.TempDir(), "SHA256SUMS")
	sums := []byte("0123  yomi-server_1.0.0_linux_amd64.tar.gz\n")
	if err := os.WriteFile(file, sums, 0o644); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == "RELEASE_SIGNING_KEY" {
			return priv
		}
		return ""
	}
	out.Reset()
	if code := run([]string{"-sign", file}, env, &out, &errOut); code != 0 {
		t.Fatalf("-sign exit %d: %s", code, errOut.String())
	}
	sig, err := os.ReadFile(file + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(sig), "\n") != 1 || !strings.HasSuffix(string(sig), "\n") {
		t.Fatalf("signature file %q: want one line", sig)
	}
	if strings.Contains(out.String()+errOut.String(), priv) {
		t.Fatal("-sign printed the private key")
	}
	if err := selfupdate.Verify(sums, sig, []string{pub}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestReleaseSignWithoutKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "SHA256SUMS")
	os.WriteFile(file, []byte("x"), 0o644)
	var out, errOut bytes.Buffer
	for _, key := range []string{"", "bm90IGEgc2VlZA=="} { // empty; base64 of the wrong length
		env := func(string) string { return key }
		if code := run([]string{"-sign", file}, env, &out, &errOut); code == 0 {
			t.Fatalf("-sign with key %q: want a failure", key)
		}
		if _, err := os.Stat(file + ".sig"); err == nil {
			t.Fatalf("-sign with key %q wrote a signature", key)
		}
	}
}
