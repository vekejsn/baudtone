// Package burst implements pulse shaping and timing recovery shared by
// the half-duplex 8 kHz fax modems.
package burst

import (
	"math"
	"math/cmplx"

	"baudtone/dsp"
)

type Modulator struct {
	baud, phase   int
	symbols       [13]complex128
	pulse         [20][13]float64
	carrier, step complex128
}

func NewModulator(baud, hz int, beta float64) Modulator {
	t := Modulator{baud: baud, phase: 8000, carrier: 1, step: cmplx.Rect(1, 2*math.Pi*float64(hz)/8000)}
	for i := range t.pulse {
		for j := range t.symbols {
			t.pulse[i][j] = dsp.RootRaisedCosine(float64(j-6)+float64(i)/20, beta)
		}
	}
	return t
}

func (t *Modulator) Ready() bool { return t.phase >= 8000 }
func (t *Modulator) Symbol(v complex128) {
	t.phase -= 8000
	copy(t.symbols[1:], t.symbols[:])
	t.symbols[0] = v
}

func (t *Modulator) Next(gain float64) int16 {
	var z complex128
	for i, c := range t.pulse[t.phase/400] {
		z += complex(c, 0) * t.symbols[i]
	}
	t.phase += t.baud
	v := real(z * t.carrier)
	t.carrier *= t.step
	return dsp.Clip(gain * v)
}

type Matched struct {
	taps, pos, cursor   int
	Period, Wait, Power float64
	drift               float64
	filter              [81]float64
	samples             [81]complex128
	base                [512]complex128
	carrier, step, Prev complex128
}

func NewMatched(baud, hz int, beta float64) Matched {
	r := Matched{Period: 8000 / float64(baud), carrier: 1, step: cmplx.Rect(1, -2*math.Pi*float64(hz)/8000)}
	n := int(math.Round(6 * r.Period))
	r.taps = 2*n + 1
	for i := range r.taps {
		r.filter[i] = dsp.RootRaisedCosine(float64(i-n)/r.Period, beta) / r.Period
	}
	return r
}

func (r *Matched) Push(x int16) {
	r.samples[r.pos] = complex(float64(x), 0) * r.carrier
	r.carrier *= r.step
	j := r.pos
	var z complex128
	for _, c := range r.filter[:r.taps] {
		z += complex(c, 0) * r.samples[j]
		if j--; j < 0 {
			j = r.taps - 1
		}
	}
	r.pos = (r.pos + 1) % r.taps
	r.cursor = (r.cursor + 1) & 511
	r.base[r.cursor] = z
	r.Power += .025 * (Power(z) - r.Power)
	r.Wait--
}

func Power(v complex128) float64 { return real(v)*real(v) + imag(v)*imag(v) }
func (r *Matched) At(age float64) complex128 {
	i := int(age)
	// One sample of lookahead allows a cubic interpolator. At 2400 baud
	// linear interpolation noticeably attenuates alternating symbols.
	p := r.cursor - i
	a, b, c, d := r.base[p&511], r.base[(p-1)&511], r.base[(p-2)&511], r.base[(p-3)&511]
	f := complex(age-float64(i), 0)
	return b + .5*f*(c-a+f*(2*a-5*b+4*c-d+f*(3*(b-c)+d-a)))
}

// Symbol runs the Gardner timing loop. Wait is relative to the most
// recent PCM sample; a negative wait gives the fractional sampling age.
func (r *Matched) Symbol() complex128 {
	v := r.At(-r.Wait)
	mid := r.At(r.Period/2 - r.Wait)
	e := real((r.Prev-v)*cmplx.Conj(mid)) / max(r.Power, 1e4)
	r.drift = min(.005, max(-.005, r.drift+.00008*e))
	r.Wait += r.Period + r.drift + .035*e
	r.Prev = v
	return v
}
