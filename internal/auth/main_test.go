package auth

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// Fast tests; TestPINIterationsDefault checks the real value.
	pinIterations = 1000
	os.Exit(m.Run())
}
