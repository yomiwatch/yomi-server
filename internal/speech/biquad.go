package speech

import "math"

// biquad is a second-order IIR filter (direct form I).
type biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

func (f *biquad) step(x float64) float64 {
	y := f.b0*x + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
	f.x2, f.x1 = f.x1, x
	f.y2, f.y1 = f.y1, y
	return y
}

// highpass is a Butterworth high-pass at hz for the detector's sample rate.
func highpass(hz float64) *biquad {
	cos, alpha, a0 := biquadParams(hz)
	return &biquad{
		b0: (1 + cos) / 2 / a0, b1: -(1 + cos) / a0, b2: (1 + cos) / 2 / a0,
		a1: -2 * cos / a0, a2: (1 - alpha) / a0,
	}
}

// lowpass is a Butterworth low-pass at hz for the detector's sample rate.
func lowpass(hz float64) *biquad {
	cos, alpha, a0 := biquadParams(hz)
	return &biquad{
		b0: (1 - cos) / 2 / a0, b1: (1 - cos) / a0, b2: (1 - cos) / 2 / a0,
		a1: -2 * cos / a0, a2: (1 - alpha) / a0,
	}
}

// biquadParams returns cos(w0), alpha and a0 of an RBJ biquad with Q = 1/sqrt 2.
func biquadParams(hz float64) (cos, alpha, a0 float64) {
	w0 := 2 * math.Pi * hz / sampleRate
	alpha = math.Sin(w0) / math.Sqrt2 // sin / (2Q), Q = 1/sqrt 2
	return math.Cos(w0), alpha, 1 + alpha
}
