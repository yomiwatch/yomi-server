package audioseg

import (
	"math/rand"
	"testing"
)

// noise gives n random fingerprint values.
func noise(r *rand.Rand, n int) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		out[i] = r.Uint32()
	}
	return out
}

// flipped gives v with up to bits different random bits flipped.
func flipped(r *rand.Rand, v uint32, bits int) uint32 {
	for i := 0; i < bits; i++ {
		v ^= 1 << uint(r.Intn(32))
	}
	return v
}

// paste copies block into dst at at, each value with up to bits bits flipped.
func paste(r *rand.Rand, dst []uint32, at int, block []uint32, bits int) {
	for i, v := range block {
		dst[at+i] = flipped(r, v, bits)
	}
}

func near(got, want, tol int) bool {
	d := got - want
	return d >= -tol && d <= tol
}

func TestLongestRunFindsSharedBlock(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	block := noise(r, 400)
	a, b := noise(r, 2000), noise(r, 2000)
	paste(r, a, 100, block, 0)
	paste(r, b, 250, block, 0)

	got, ok := longestRun(a, b)
	if !ok {
		t.Fatal("no run")
	}
	if !near(got.a, 100, 2) || !near(got.b, 250, 2) || !near(got.n, 400, 4) {
		t.Fatalf("run = %+v, want {100 250 ~400}", got)
	}
}

func TestLongestRunToleratesNoise(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	block := noise(r, 400)
	a, b := noise(r, 2000), noise(r, 2000)
	paste(r, a, 300, block, 3)
	paste(r, b, 700, block, 3)
	// Gaps of 2 unrelated values every 50 values in one copy.
	for i := 20; i < 380; i += 50 {
		b[700+i] = r.Uint32()
		b[700+i+1] = r.Uint32()
	}

	got, ok := longestRun(a, b)
	if !ok {
		t.Fatal("no run")
	}
	if !near(got.a, 300, 2) || !near(got.b, 700, 2) || !near(got.n, 400, 4) {
		t.Fatalf("run = %+v, want {300 700 ~400}", got)
	}
}

func TestLongestRunNoiseOnly(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	a, b := noise(r, 4800), noise(r, 4800)
	got, _ := longestRun(a, b)
	if float64(got.n)*step >= 15 {
		t.Fatalf("noise gave a run of %d values (%.1f s)", got.n, float64(got.n)*step)
	}
}

func TestRunsNonOverlappingLongestFirst(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	long, short := noise(r, 300), noise(r, 100)
	a, b := noise(r, 2000), noise(r, 2000)
	paste(r, a, 100, short, 0)
	paste(r, b, 1500, short, 0)
	paste(r, a, 800, long, 0)
	paste(r, b, 200, long, 0)

	got := runs(a, b, 50)
	if len(got) != 2 {
		t.Fatalf("runs = %+v, want 2", got)
	}
	if !near(got[0].a, 800, 2) || !near(got[0].b, 200, 2) || !near(got[0].n, 300, 4) {
		t.Fatalf("first run = %+v, want {800 200 ~300}", got[0])
	}
	if !near(got[1].a, 100, 2) || !near(got[1].b, 1500, 2) || !near(got[1].n, 100, 4) {
		t.Fatalf("second run = %+v, want {100 1500 ~100}", got[1])
	}
}

func BenchmarkLongestRun(b *testing.B) {
	r := rand.New(rand.NewSource(5))
	x, y := noise(r, 4800), noise(r, 4800)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		longestRun(x, y)
	}
}

func BenchmarkSane(b *testing.B) {
	r := rand.New(rand.NewSource(5))
	x, y := noise(r, 4800), noise(r, 4800)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sane(x, y, introMinS, introMaxS)
	}
}
