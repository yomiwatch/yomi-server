// Package kdf runs the slow password and PIN derivations (PBKDF2, 600,000
// iterations, a large fraction of a second of CPU each) through one shared
// limit, so a burst of sign-in or PIN attempts (from many addresses) can
// use at most half of the cores and never starves playback (ffmpeg).
package kdf

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"runtime"
)

// slots bounds the derivations running at the same time.
var slots = make(chan struct{}, max(1, runtime.NumCPU()/2))

// Key is pbkdf2.Key with SHA-256, waiting for a free slot first.
func Key(password string, salt []byte, iterations, keyLen int) ([]byte, error) {
	slots <- struct{}{}
	defer func() { <-slots }()
	return pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
}

// Slots is the number of derivations that may run at the same time.
func Slots() int { return cap(slots) }
