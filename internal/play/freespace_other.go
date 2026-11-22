//go:build !(linux || darwin)

package play

import "math"

// freeSpace cannot be determined on this platform; never block.
func freeSpace(string) (uint64, error) { return math.MaxUint64, nil }
