// Package connect links the server to Yomi Connect: registration, the LAN
// address as <id>.s.yomi.watch, claiming pairing codes, the TMDB key and a
// Let's Encrypt certificate via DNS-01.
package connect

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	keyFile = "identity.key"
	idFile  = "identity.json"
)

type identityJSON struct {
	ID string `json:"id"`
	// AddressSet: an address was set at Yomi Connect for this id. Connect
	// keeps such a registration; one without an address is removed after
	// 7 days, and only then may the server register again by itself.
	// Missing (a file from before this field) counts as true.
	AddressSet *bool `json:"addressSet,omitempty"`
}

// identity is what identity.json holds.
type identity struct {
	id         string
	addressSet bool
}

// LoadOrCreateIdentity reads the Ed25519 key from <dir>/identity.key and the
// server id from <dir>/identity.json. If the key is missing, one is created
// (PKCS#8 PEM, permissions 0600). Yomi Connect assigns the id at
// registration; before the first registration it is empty.
func LoadOrCreateIdentity(dir string) (ed25519.PrivateKey, string, error) {
	priv, err := loadKey(filepath.Join(dir, keyFile))
	if errors.Is(err, fs.ErrNotExist) {
		priv, err = createKey(filepath.Join(dir, keyFile))
	}
	if err != nil {
		return nil, "", err
	}
	id, err := readIdentity(dir)
	if err != nil {
		return nil, "", err
	}
	return priv, id.id, nil
}

// readIdentity reads identity.json; a missing file is the zero identity.
func readIdentity(dir string) (identity, error) {
	data, err := os.ReadFile(filepath.Join(dir, idFile))
	if errors.Is(err, fs.ErrNotExist) {
		return identity{}, nil
	}
	if err != nil {
		return identity{}, fmt.Errorf("read identity: %w", err)
	}
	var j identityJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return identity{}, fmt.Errorf("read identity: %s is invalid: %w", idFile, err)
	}
	return identity{id: j.ID, addressSet: j.AddressSet == nil || *j.AddressSet}, nil
}

// StoredID returns the server id stored in <dir>/identity.json, or ""
// when the server never registered. Unlike LoadOrCreateIdentity it creates
// nothing.
func StoredID(dir string) (string, error) {
	id, err := readIdentity(dir)
	return id.id, err
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("read server key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("server key %s is not a PEM key", path)
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("server key %s is invalid: %w", path, err)
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("server key %s is not an Ed25519 key", path)
	}
	return priv, nil
}

// newKey replaces the server key with a new one, for when Yomi Connect
// already has the old key registered under an id this server lost.
func newKey(dir string) (ed25519.PrivateKey, error) {
	return createKey(filepath.Join(dir, keyFile))
}

func createKey(path string) (ed25519.PrivateKey, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := writeFileAtomic(path, data); err != nil {
		return nil, fmt.Errorf("store server key: %w", err)
	}
	return priv, nil
}

// saveIdentity stores the id assigned by Yomi Connect and whether an
// address was set for it; an empty id forgets the registration.
func saveIdentity(dir string, id identity) error {
	data, err := json.Marshal(identityJSON{ID: id.id, AddressSet: &id.addressSet})
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, idFile), data); err != nil {
		return fmt.Errorf("store identity: %w", err)
	}
	return nil
}

// writeFileAtomic writes via a temporary file (0600) and renames it.
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
