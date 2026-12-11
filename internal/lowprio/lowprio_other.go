//go:build !linux && !darwin

// Package lowprio runs a child process at the lowest priority.
package lowprio

// Process is a no-op on this platform.
func Process(int) {}
