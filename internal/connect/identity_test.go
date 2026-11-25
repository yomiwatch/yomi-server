package connect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIdentityCreatedOnce(t *testing.T) {
	dir := t.TempDir()
	k1, id, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		t.Fatalf("id before registration %q, want empty", id)
	}
	if len(k1) == 0 {
		t.Fatal("no key")
	}
	st, err := os.Stat(filepath.Join(dir, "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("permissions %v, want 0600", st.Mode().Perm())
	}
	k2, _, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !k1.Equal(k2) {
		t.Fatal("key not reused")
	}

	if err := saveIdentity(dir, identity{id: "srv123"}); err != nil {
		t.Fatal(err)
	}
	k3, id, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id != "srv123" || !k1.Equal(k3) {
		t.Fatalf("id %q, key equal %v", id, k1.Equal(k3))
	}
}

func TestIdentityBrokenKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity.key"), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateIdentity(dir); err == nil {
		t.Fatal("expected an error for an unreadable key")
	}
}
