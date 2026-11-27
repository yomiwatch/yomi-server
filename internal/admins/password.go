package admins

import (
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

// TemporaryPassword returns a random temporary password (see
// accounts.TemporaryPassword).
func TemporaryPassword() (string, error) { return accounts.TemporaryPassword() }
