//go:build !unix

package selfupdate

import "errors"

// ErrLocked means another update holds the lock.
var ErrLocked = errors.New("another update is running")

// UpdateLock is a no-op outside Unix (updates only run on Linux).
type UpdateLock struct{}

// Lock does not lock outside Unix.
func Lock(string) (*UpdateLock, error) { return &UpdateLock{}, nil }

// Unlock does nothing.
func (*UpdateLock) Unlock() {}
