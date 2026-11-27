// Package accounts holds what administrator and watcher accounts share:
// password hashing and length rules, username normalization, session
// tokens and the per-username sign-in lockout.
package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/kdf"
)

var (
	ErrInvalidUsername  = errors.New("accounts: invalid username")
	ErrPasswordTooShort = errors.New("accounts: password too short")
	ErrPasswordTooLong  = errors.New("accounts: password too long")
)

const (
	// DefaultPasswordIterations is the number of PBKDF2-SHA256 iterations
	// for new password hashes.
	DefaultPasswordIterations = 600000
	passwordSaltLen           = 16
	passwordKeyLen            = 32

	// MaxPasswordLen bounds a password to 1024 bytes.
	MaxPasswordLen = 1024
)

// PasswordIterations is the number of PBKDF2 iterations used by
// HashPassword; only tests lower it.
var PasswordIterations = DefaultPasswordIterations

// HashPassword returns "pbkdf2-sha256$<iterations>$<salt>$<key>" (raw
// standard base64).
func HashPassword(pw string) (string, error) {
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := kdf.Key(pw, salt, PasswordIterations, passwordKeyLen)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", PasswordIterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// CheckPassword reports whether pw matches a hash made by HashPassword.
func CheckPassword(stored, pw string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := kdf.Key(pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// CheckLen enforces the length rules for a new password: at least min
// characters, at most MaxPasswordLen bytes.
func CheckLen(pw string, min int) error {
	switch {
	case len(pw) > MaxPasswordLen:
		return ErrPasswordTooLong
	case utf8.RuneCountInString(pw) < min:
		return ErrPasswordTooShort
	}
	return nil
}

var usernameRE = regexp.MustCompile(`^[a-z0-9._-]{2,32}$`)

// NormalizeUsername trims and lower-cases raw and checks it against
// ^[a-z0-9._-]{2,32}$.
func NormalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernameRE.MatchString(u) {
		return "", ErrInvalidUsername
	}
	return u, nil
}

// HashSecret returns the hex sha256 of a token, as stored in the database.
func HashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// NewToken returns 32 random bytes, base64url without padding.
func NewToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// fallbackDummyHash is a fixed hash (600 000 iterations) of a password
// nobody uses, for when DummyHash cannot build its own.
const fallbackDummyHash = "pbkdf2-sha256$600000$a/bWgkv5YhrKcCUj9DK/CQ$EwY48xLGSI9LwVjX99K9xDoSo5nj9xIobdQhPGGxfho"

var (
	dummyOnce sync.Once
	dummyHash string
)

// DummyHash returns a valid password hash of a password nobody uses.
// Sign-ins for unknown usernames check against it, so they cost as much as
// those for existing ones. It is computed once and cached.
func DummyHash() string {
	dummyOnce.Do(func() {
		h, err := HashPassword("not-a-real-password")
		if err != nil {
			h = fallbackDummyHash
		}
		dummyHash = h
	})
	return dummyHash
}

// TemporaryPassword returns three random words and two random digits,
// joined with "-", e.g. "lamp-river-stone-71".
func TemporaryPassword() (string, error) {
	parts := make([]string, 0, 4)
	for range 3 {
		i, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
		if err != nil {
			return "", err
		}
		parts = append(parts, words[i.Int64()])
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		return "", err
	}
	parts = append(parts, fmt.Sprintf("%02d", n.Int64()))
	return strings.Join(parts, "-"), nil
}
