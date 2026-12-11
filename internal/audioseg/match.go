package audioseg

import (
	"math/bits"
	"sort"
)

// run is a stretch where two prints match: it starts at a in the first print,
// at b in the second, and is n values long.
type run struct{ a, b, n int }

// same reports whether two fingerprint values match.
func same(x, y uint32) bool { return bits.OnesCount32(x^y) <= maxBitDiff }

// scan slides b over a, one offset at a time, and calls emit for every run:
// a stretch that starts and ends with matching values, with at most maxGap
// non-matching values in a row inside it.
func scan(a, b []uint32, emit func(run)) {
	for d := -(len(a) - 1); d < len(b); d++ { // d = index in b − index in a
		lo, hi := max(0, -d), min(len(a), len(b)-d)
		in, start, last := false, 0, 0
		for i := lo; i < hi; i++ {
			if same(a[i], b[i+d]) {
				if !in {
					in, start = true, i
				}
				last = i
			} else if in && i-last > maxGap {
				emit(run{start, start + d, last + 1 - start})
				in = false
			}
		}
		if in {
			emit(run{start, start + d, last + 1 - start})
		}
	}
}

// longestRun gives the longest run of a and b; false when nothing matches.
func longestRun(a, b []uint32) (run, bool) {
	var best run
	scan(a, b, func(r run) {
		if r.n > best.n {
			best = r
		}
	})
	return best, best.n > 0
}

// runs gives the runs of at least minLen values that do not overlap on a,
// longest first.
func runs(a, b []uint32, minLen int) []run {
	var all []run
	scan(a, b, func(r run) {
		if r.n >= minLen {
			all = append(all, r)
		}
	})
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].a < all[j].a
	})
	var out []run
	for _, r := range all {
		free := true
		for _, o := range out {
			if r.a < o.a+o.n && o.a < r.a+r.n {
				free = false
				break
			}
		}
		if free {
			out = append(out, r)
		}
	}
	return out
}

// flat reports whether run r of a and b is self-similar in either print
// (silence or a steady sound rather than something that repeats).
func flat(a, b []uint32, r run) bool {
	return selfSimilar(a[r.a:r.a+r.n]) || selfSimilar(b[r.b:r.b+r.n])
}

// selfSimilar reports whether more than maxSelfSimilar of the values of p
// match the value selfLag values later.
func selfSimilar(p []uint32) bool {
	if len(p) <= selfLag {
		return false
	}
	n := 0
	for i := 0; i+selfLag < len(p); i++ {
		if same(p[i], p[i+selfLag]) {
			n++
		}
	}
	return float64(n) > maxSelfSimilar*float64(len(p)-selfLag)
}
