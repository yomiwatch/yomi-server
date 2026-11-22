// Package connect koppelt de server aan Yomi Connect: registratie, het
// LAN-adres als <id>.s.yomi.watch, koppelcodes claimen, de TMDB-sleutel en
// een Let's Encrypt-certificaat via DNS-01.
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
}

// LoadOrCreateIdentity leest de Ed25519-sleutel uit <dir>/identity.key en het
// server-id uit <dir>/identity.json. Ontbreekt de sleutel, dan wordt er een
// gemaakt (PKCS#8-PEM, rechten 0600). Het id kent Yomi Connect toe bij de
// registratie; vóór de eerste registratie is het leeg.
func LoadOrCreateIdentity(dir string) (ed25519.PrivateKey, string, error) {
	priv, err := loadKey(filepath.Join(dir, keyFile))
	if errors.Is(err, fs.ErrNotExist) {
		priv, err = createKey(filepath.Join(dir, keyFile))
	}
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, idFile))
	if errors.Is(err, fs.ErrNotExist) {
		return priv, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("identiteit lezen: %w", err)
	}
	var j identityJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, "", fmt.Errorf("identiteit lezen: %s is ongeldig: %w", idFile, err)
	}
	return priv, j.ID, nil
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("serversleutel lezen: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("serversleutel %s is geen PEM-sleutel", path)
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("serversleutel %s is ongeldig: %w", path, err)
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("serversleutel %s is geen Ed25519-sleutel", path)
	}
	return priv, nil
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
		return nil, fmt.Errorf("serversleutel opslaan: %w", err)
	}
	return priv, nil
}

// saveIdentityID bewaart het door Yomi Connect toegekende id.
func saveIdentityID(dir, id string) error {
	data, err := json.Marshal(identityJSON{ID: id})
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, idFile), data); err != nil {
		return fmt.Errorf("identiteit opslaan: %w", err)
	}
	return nil
}

// writeFileAtomic schrijft via een tijdelijk bestand (0600) en hernoemt.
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
