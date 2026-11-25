package admins

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/accounts"
)

const (
	// DefaultPasswordIterations is the number of PBKDF2-SHA256 iterations
	// for new password hashes.
	DefaultPasswordIterations = accounts.DefaultPasswordIterations

	// MinPasswordLen and MaxPasswordLen bound a password: at least 8
	// characters, at most 1024 bytes.
	MinPasswordLen = 8
	MaxPasswordLen = accounts.MaxPasswordLen
)

// HashPassword returns a salted PBKDF2 hash of pw (see accounts.HashPassword).
func HashPassword(pw string) (string, error) { return accounts.HashPassword(pw) }

// CheckPassword reports whether pw matches a hash made by HashPassword.
func CheckPassword(stored, pw string) bool { return accounts.CheckPassword(stored, pw) }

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
