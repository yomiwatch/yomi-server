package connect

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func pubOf(t *testing.T, dir string) string {
	t.Helper()
	priv, _, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
}

// identity.json lost, identity.key kept: Connect answers 409 for the key,
// and the server registers with a new one.
func TestRegisterWithTakenKeyUsesNewKey(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	old := pubOf(t, e.cfg.ConfigDir)
	e.fake.set(func(f *fakeConnect) { f.taken = map[string]bool{old: true} })
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "address", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	if pubOf(t, e.cfg.ConfigDir) == old {
		t.Fatal("the key was not replaced")
	}
	if id, _ := StoredID(e.cfg.ConfigDir); id != "srv1" {
		t.Fatalf("stored id %q", id)
	}
}

func writeIdentity(t *testing.T, dir, json string) {
	t.Helper()
	pubOf(t, dir) // creates the key
	if err := os.WriteFile(filepath.Join(dir, idFile), []byte(json), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A registration that never got an address and that Connect removed (every
// signed call: invalid_signature) is registered again.
func TestRemovedRegistrationRegistersAgain(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	writeIdentity(t, e.cfg.ConfigDir, `{"id":"srv1","addressSet":false}`)
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "registering again", func() bool { return e.fake.snapshot().registers == 1 })
	waitFor(t, "address", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	if r := e.fake.snapshot().rejected; r < rejectLimit {
		t.Fatalf("registered again after %d refusals, want %d", r, rejectLimit)
	}
	waitFor(t, "identity with address", func() bool {
		id, err := readIdentity(e.cfg.ConfigDir)
		return err == nil && id.id == "srv1" && id.addressSet
	})
}

// A registration that had an address is never dropped: invalid_signature
// can also be a wrong clock, and TVs use its hostname. Files from before
// addressSet count as having one.
func TestRegistrationWithAddressIsKept(t *testing.T) {
	for _, file := range []string{`{"id":"srv1","addressSet":true}`, `{"id":"srv1"}`} {
		e := newEnv(t)
		e.cfg.AdvertiseIP = "10.0.0.2"
		writeIdentity(t, e.cfg.ConfigDir, file)
		s := e.service(Options{})
		if err := s.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "refusals", func() bool { return e.fake.snapshot().rejected >= 2*rejectLimit })
		if n := e.fake.snapshot().registers; n != 0 {
			t.Fatalf("%s: registered again (%d)", file, n)
		}
		if id, _ := StoredID(e.cfg.ConfigDir); id != "srv1" {
			t.Fatalf("%s: stored id %q", file, id)
		}
	}
}

// After setting the address the identity records it.
func TestAddressSetIsStored(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "address", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	waitFor(t, "stored", func() bool {
		id, err := readIdentity(e.cfg.ConfigDir)
		return err == nil && id.addressSet
	})
}
