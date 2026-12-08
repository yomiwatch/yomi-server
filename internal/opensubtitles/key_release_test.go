//go:build release

package opensubtitles

import "testing"

// TestBuiltinAPIKeySet stops a release without a built-in API key.
func TestBuiltinAPIKeySet(t *testing.T) {
	if BuiltinAPIKey == "" {
		t.Fatal("set BuiltinAPIKey in internal/opensubtitles/key.go before releasing")
	}
}
