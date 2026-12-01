//go:build unix

package selfupdate

import (
	"errors"
	"os"
	"syscall"
)

// ErrLocked means another update holds the lock.
var ErrLocked = errors.New("another update is running")

// UpdateLock is an exclusive lock on a file; the system drops it when the
// process ends, however it ends.
type UpdateLock struct{ f *os.File }

// Lock takes an exclusive, non-blocking lock on path (created when
// missing). ErrLocked when someone else holds it.
func Lock(path string) (*UpdateLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return &UpdateLock{f}, nil
}

// Unlock releases the lock.
func (l *UpdateLock) Unlock() { l.f.Close() }
