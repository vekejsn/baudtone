package burst

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"

	"baudtone/dsp"
)

func TestMatchedAgainstConvolution(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	for _, baud := range []int{1200, 1600, 2400} {
		beta := .5
		if baud == 2400 {
			beta = .25
		}
		r := NewMatched(baud, 1800, beta)
		n := int(math.Round(6 * r.Period))
		taps := make([]float64, 2*n+1)
		history := make([]complex128, len(taps))
		for i := range taps {
			taps[i] = dsp.RootRaisedCosine(float64(i-n)/r.Period, beta) / r.Period
		}
		for i := range 2048 {
			x := int16(rng.Uint32())
			copy(history[1:], history)
			history[0] = cmplx.Rect(float64(x), -2*math.Pi*float64(i%80*1800)/8000)
			var want complex128
			for j, c := range taps {
				want += complex(c, 0) * history[j]
			}
			r.Push(x)
			// Pairing symmetric taps changes summation order.
			if got := r.base[r.cursor]; cmplx.Abs(got-want) > 1e-9 {
				t.Fatalf("%d baud, sample %d: got %v, want %v", baud, i, got, want)
			}
		}
	}
}
