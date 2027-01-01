// Package burst implements signal processing shared by the 8 kHz QAM modems.
package burst

import (
	"math"
	"math/cmplx"

	"baudtone/dsp"
)

type Modulator struct {
	baud, phase int
	symbols     [13]complex128
	pulse       *pulseTable
	carrier     oscillator
}

// Both QAM carriers complete an integral number of cycles in 80 samples.
// Share one period across calls and avoid phase drift on long transfers.
type oscillator struct {
	wave *[80]complex128
	pos  int
}

func wave(hz int) *[80]complex128 {
	var w [80]complex128
	for i := range w {
		w[i] = cmplx.Rect(1, 2*math.Pi*float64(i*hz)/8000)
	}
	return &w
}

var wave1700, wave1800 = wave(1700), wave(1800)

func carrier(hz int) oscillator {
	switch hz {
	case 1700:
		return oscillator{wave: wave1700}
	case 1800:
		return oscillator{wave: wave1800}
	default:
		panic("unsupported QAM carrier")
	}
}

func (o *oscillator) next() complex128 {
	v := o.wave[o.pos]
	o.pos++
	if o.pos == len(o.wave) {
		o.pos = 0
	}
	return v
}

type pulseTable [20][13]float64

func pulses(beta float64) *pulseTable {
	var table pulseTable
	for i := range table {
		for j := range table[i] {
			table[i][j] = dsp.RootRaisedCosine(float64(j-6)+float64(i)/20, beta)
		}
	}
	return &table
}

// Only the roll-off affects the transmit pulse, not baud or carrier.
var quarter, half = pulses(.25), pulses(.5)

func NewModulator(baud, hz int, beta float64) Modulator {
	t := Modulator{baud: baud, phase: 8000, carrier: carrier(hz)}
	switch beta {
	case .25:
		t.pulse = quarter
	case .5:
		t.pulse = half
	default:
		t.pulse = pulses(beta)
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
	var x, y float64
	for i, c := range &t.pulse[t.phase/400] {
		x += c * real(t.symbols[i])
		y += c * imag(t.symbols[i])
	}
	t.phase += t.baud
	w := t.carrier.next()
	v := x*real(w) - y*imag(w)
	return dsp.Clip(gain * v)
}

// Acquisition looks back up to 64 symbols plus cubic interpolation.
// At 2400 baud this fits in 256 samples; V.27ter needs up to 431.
type Matched = matched[[256]complex128]
type LongMatched = matched[[512]complex128]

type matched[T [256]complex128 | [512]complex128] struct {
	taps, pos, cursor   int
	Period, Wait, Power float64
	drift               float64
	filter              [41]float64
	samples             [162]complex128
	base                T
	carrier             oscillator
	Prev                complex128
}

func NewMatched(baud, hz int, beta float64) Matched {
	var r Matched
	r.init(baud, hz, beta)
	return r
}

func NewLongMatched(baud, hz int, beta float64) LongMatched {
	var r LongMatched
	r.init(baud, hz, beta)
	return r
}

func (r *matched[T]) init(baud, hz int, beta float64) {
	r.Period, r.carrier = 8000/float64(baud), carrier(hz)
	n := int(math.Round(6 * r.Period))
	r.taps = 2*n + 1
	for i := 0; i <= n; i++ {
		r.filter[i] = dsp.RootRaisedCosine(float64(i-n)/r.Period, beta) / r.Period
	}
}

func (r *matched[T]) Push(x int16) {
	// Mirror the ring so the complete symmetric FIR window is contiguous.
	w := r.carrier.next()
	v := complex(float64(x)*real(w), -float64(x)*imag(w))
	r.samples[r.pos], r.samples[r.pos+r.taps] = v, v
	r.pos++
	if r.pos == r.taps {
		r.pos = 0
	}
	h := r.samples[r.pos : r.pos+r.taps]
	n := len(h) / 2
	var a, b complex128
	for i := 0; i+1 < n; i += 2 {
		a += complex(r.filter[i], 0) * (h[i] + h[2*n-i])
		b += complex(r.filter[i+1], 0) * (h[i+1] + h[2*n-i-1])
	}
	if n%2 != 0 {
		a += complex(r.filter[n-1], 0) * (h[n-1] + h[n+1])
	}
	z := a + b + complex(r.filter[n], 0)*h[n]
	r.cursor = (r.cursor + 1) & (len(r.base) - 1)
	r.base[r.cursor] = z
	r.Power += .025 * (Power(z) - r.Power)
	r.Wait--
}

func Power(v complex128) float64 { return real(v)*real(v) + imag(v)*imag(v) }
func cubic(a, b, c, d, f float64) float64 {
	return b + .5*f*(c-a+f*(2*a-5*b+4*c-d+f*(3*(b-c)+d-a)))
}

func (r *matched[T]) At(age float64) complex128 {
	i := int(age)
	// One sample of lookahead allows a cubic interpolator. At 2400 baud
	// linear interpolation noticeably attenuates alternating symbols.
	p := r.cursor - i
	mask := len(r.base) - 1
	a, b, c, d := r.base[p&mask], r.base[(p-1)&mask], r.base[(p-2)&mask], r.base[(p-3)&mask]
	f := age - float64(i)
	return complex(cubic(real(a), real(b), real(c), real(d), f), cubic(imag(a), imag(b), imag(c), imag(d), f))
}

// Symbol runs the Gardner timing loop. Wait is relative to the most
// recent PCM sample; a negative wait gives the fractional sampling age.
func (r *matched[T]) Symbol() (mid, v complex128) {
	v = r.At(-r.Wait)
	mid = r.At(r.Period/2 - r.Wait)
	e := real((r.Prev-v)*cmplx.Conj(mid)) / max(r.Power, 1e4)
	r.drift = min(.005, max(-.005, r.drift+.00008*e))
	r.Wait += r.Period + r.drift + .035*e
	r.Prev = v
	return mid, v
}
