package auth

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Snelle tests; TestPINIterationsDefault controleert de echte waarde.
	pinIterations = 1000
	os.Exit(m.Run())
}
