package dsp

import "math"

// RootRaisedCosine returns the impulse response at t symbol intervals from
// the peak. The pulse has unit energy in normalized symbol time.
func RootRaisedCosine(t, beta float64) float64 {
	t = math.Abs(t)
	if t < 1e-10 {
		return 1 + beta*(4/math.Pi-1)
	}
	x := 4 * beta * t
	if math.Abs(x-1) < 1e-10 {
		s, c := math.Sincos(math.Pi / (4 * beta))
		return beta / math.Sqrt2 * ((1+2/math.Pi)*s + (1-2/math.Pi)*c)
	}
	return (math.Sin(math.Pi*t*(1-beta)) + x*math.Cos(math.Pi*t*(1+beta))) / (math.Pi * t * (1 - x*x))
}
