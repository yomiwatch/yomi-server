package connect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIdentityEenmaligAangemaakt(t *testing.T) {
	dir := t.TempDir()
	k1, id, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		t.Fatalf("id vóór registratie %q, verwacht leeg", id)
	}
	if len(k1) == 0 {
		t.Fatal("geen sleutel")
	}
	st, err := os.Stat(filepath.Join(dir, "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("rechten %v, verwacht 0600", st.Mode().Perm())
	}
	k2, _, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !k1.Equal(k2) {
		t.Fatal("sleutel niet hergebruikt")
	}

	if err := saveIdentityID(dir, "srv123"); err != nil {
		t.Fatal(err)
	}
	k3, id, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id != "srv123" || !k1.Equal(k3) {
		t.Fatalf("id %q, sleutel gelijk %v", id, k1.Equal(k3))
	}
}

func TestIdentityKapotteSleutel(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity.key"), []byte("rommel"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateIdentity(dir); err == nil {
		t.Fatal("verwachtte fout bij onleesbare sleutel")
	}
}
