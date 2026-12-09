package speech

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subsync"
)

const testRate = 16000

type burst struct{ start, dur time.Duration }

// synth renders total seconds of PCM: low white noise everywhere, plus each
// burst as band-limited (300-3000 Hz) noise whose envelope follows a 4 Hz
// raised cosine. gain scales the bursts only.
func synth(total time.Duration, bursts []burst, gain float64) []byte {
	rng := rand.New(rand.NewSource(1))
	n := int(total.Seconds() * testRate)
	x := make([]float64, n)
	for i := range x {
		x[i] = (rng.Float64()*2 - 1) * 20
	}
	const comps = 40
	var freq, phase [comps]float64
	for k := range freq {
		freq[k] = 300 + rng.Float64()*2700
		phase[k] = rng.Float64() * 2 * math.Pi
	}
	for _, b := range bursts {
		from := int(b.start.Seconds() * testRate)
		to := int((b.start + b.dur).Seconds() * testRate)
		for i := from; i < to && i < n; i++ {
			t := float64(i-from) / testRate
			env := 0.5 * (1 - math.Cos(2*math.Pi*4*t))
			var s float64
			for k := range freq {
				s += math.Sin(2*math.Pi*freq[k]*float64(i)/testRate + phase[k])
			}
			x[i] += gain * 6000 * env * s / math.Sqrt(comps/2)
		}
	}
	return toPCM(x)
}

func toPCM(x []float64) []byte {
	buf := make([]byte, 2*len(x))
	for i, v := range x {
		v = math.Max(-32768, math.Min(32767, v))
		binary.LittleEndian.PutUint16(buf[2*i:], uint16(int16(v)))
	}
	return buf
}

func checkBursts(t *testing.T, got []subsync.Interval, bursts []burst) {
	t.Helper()
	if len(got) != len(bursts) {
		t.Fatalf("got %d intervals %v, want %d", len(got), got, len(bursts))
	}
	const tol = 100 * time.Millisecond
	for i, b := range bursts {
		if d := got[i].Start - b.start; d < -tol || d > tol {
			t.Errorf("interval %d start %v, want %v", i, got[i].Start, b.start)
		}
		if d := got[i].End - (b.start + b.dur); d < -tol || d > tol {
			t.Errorf("interval %d end %v, want %v", i, got[i].End, b.start+b.dur)
		}
	}
}

var testBursts = []burst{
	{2 * time.Second, 1 * time.Second},
	{5 * time.Second, 2 * time.Second},
	{9 * time.Second, 1500 * time.Millisecond},
}

func TestDetectSpeechBursts(t *testing.T) {
	got, err := Detect(bytes.NewReader(synth(12*time.Second, testBursts, 1)))
	if err != nil {
		t.Fatal(err)
	}
	checkBursts(t, got, testBursts)
}

func TestDetectAdaptsToLevel(t *testing.T) {
	// -30 dB on the bursts; the noise floor stays, so the threshold must follow the level.
	got, err := Detect(bytes.NewReader(synth(12*time.Second, testBursts, math.Pow(10, -30.0/20))))
	if err != nil {
		t.Fatal(err)
	}
	checkBursts(t, got, testBursts)
}

func TestDetectIgnoresHum(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	x := make([]float64, 10*testRate)
	for i := range x {
		ts := float64(i) / testRate
		x[i] = 8000*math.Sin(2*math.Pi*50*ts) + 4000*math.Sin(2*math.Pi*7900*ts) + (rng.Float64()*2-1)*20
	}
	got, err := Detect(bytes.NewReader(toPCM(x)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want no intervals", got)
	}
}

func TestDetectShortPCM(t *testing.T) {
	for _, n := range []int{0, 1, 100, 479 * 2} {
		got, err := Detect(bytes.NewReader(make([]byte, n)))
		if err != nil || len(got) != 0 {
			t.Errorf("%d bytes: got %v, %v", n, got, err)
		}
	}
}

func BenchmarkDetect(b *testing.B) {
	pcm := synth(60*time.Second, testBursts, 1)
	b.SetBytes(int64(len(pcm)))
	for i := 0; i < b.N; i++ {
		if _, err := Detect(bytes.NewReader(pcm)); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDetectDigitalSilenceWithDither(t *testing.T) {
	// Exact zeros, then faint dither: no speech, even though the dither is
	// far above the (zero) energy of the silence before it.
	for _, lsb := range []float64{1, 16} {
		rng := rand.New(rand.NewSource(3))
		x := make([]float64, 10*testRate)
		for i := 5 * testRate; i < len(x); i++ {
			x[i] = math.Round((rng.Float64()*2 - 1) * lsb)
		}
		got, err := Detect(bytes.NewReader(toPCM(x)))
		if err != nil || len(got) != 0 {
			t.Errorf("dither %v LSB: got %v, %v", lsb, got, err)
		}
	}
}
