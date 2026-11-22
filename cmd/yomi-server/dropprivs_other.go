//go:build !linux

package main

// dropToFileOwner is a no-op outside Linux.
func dropToFileOwner(string) error { return nil }
