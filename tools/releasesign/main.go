// Command releasesign makes the release signing key and signs SHA256SUMS:
//
//	go run ./tools/releasesign -genkey     prints "private: <base64 seed>" and "public: <base64 key>"
//	go run ./tools/releasesign -sign FILE  signs FILE with RELEASE_SIGNING_KEY (base64 seed), writes FILE.sig
//
// FILE.sig holds the base64 (standard, padded) of the raw 64-byte ed25519
// signature over the exact bytes of FILE, on one line.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("releasesign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	genkey := fs.Bool("genkey", false, "print a new key pair")
	file := fs.String("sign", "", "sign this file with RELEASE_SIGNING_KEY; writes FILE.sig")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *genkey == (*file != "") {
		fmt.Fprintln(stderr, "usage: releasesign -genkey | releasesign -sign FILE")
		return 2
	}
	if *genkey {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fmt.Fprintln(stderr, "releasesign:", err)
			return 1
		}
		fmt.Fprintln(stdout, "private:", base64.StdEncoding.EncodeToString(priv.Seed()))
		fmt.Fprintln(stdout, "public:", base64.StdEncoding.EncodeToString(pub))
		return 0
	}
	seed, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(getenv("RELEASE_SIGNING_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		fmt.Fprintln(stderr, "releasesign: RELEASE_SIGNING_KEY must be the base64 private key from -genkey")
		return 1
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		fmt.Fprintln(stderr, "releasesign:", err)
		return 1
	}
	priv := ed25519.NewKeyFromSeed(seed)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
	if err := os.WriteFile(*file+".sig", []byte(sig+"\n"), 0o644); err != nil {
		fmt.Fprintln(stderr, "releasesign:", err)
		return 1
	}
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Fprintf(stdout, "signed %s with public key %s\n", *file, base64.StdEncoding.EncodeToString(pub))
	return 0
}
