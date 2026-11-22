//go:build !(linux || darwin)

package play

import "math"

// freeSpace kan op dit platform niet bepaald worden; nooit blokkeren.
func freeSpace(string) (uint64, error) { return math.MaxUint64, nil }
