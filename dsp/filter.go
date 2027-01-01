package dsp

import "math"

// Correlator measures energy at a single frequency in a sliding rectangular window.
type Correlator struct {
	window           []complex128
	index            int
	sum, phase, step complex128
	scale            float64
	ticks            uint16
}

func NewCorrelator(rate, hz, size int) Correlator {
	s, c := math.Sincos(2 * math.Pi * float64(hz) / float64(rate))
	return Correlator{window: make([]complex128, size), step: complex(c, s), phase: 1, scale: 2 / float64(size*size)}
}

// Reset discards the signal history while retaining the window and frequency.
func (f *Correlator) Reset() {
	clear(f.window)
	*f = Correlator{window: f.window, step: f.step, scale: f.scale, phase: 1}
}

// Push returns mean square power in PCM units.
func (f *Correlator) Push(x float64) float64 {
	v := f.phase * complex(x, 0)
	f.sum += v - f.window[f.index]
	f.window[f.index] = v
	f.index++
	if f.index == len(f.window) {
		f.index = 0
	}
	f.phase *= f.step
	f.ticks++
	if f.ticks == 0 {
		f.phase /= complex(math.Hypot(real(f.phase), imag(f.phase)), 0)
	}
	return f.scale * (real(f.sum)*real(f.sum) + imag(f.sum)*imag(f.sum))
}

// Phasor returns the complex amplitude in the current window.
func (f *Correlator) Phasor() complex128 {
	return f.sum * complex(2/float64(len(f.window)), 0)
}
