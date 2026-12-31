package v32

import (
	"math"
	"math/cmplx"

	"baudtone/dsp"
	"baudtone/internal/burst"
)

const syncLen = 64

type receiver struct {
	filter                 burst.Matched
	eq                     dsp.Equalizer
	code                   coder
	decoder                burst.Viterbi
	sync                   [syncLen]complex128
	index, data, width     int
	window                 uint32
	best, frequency, noise float64
	trainingError          float64
	gain, symbol           complex128
}

func newReceiver(caller bool) receiver {
	r := receiver{filter: burst.NewMatched(2400, 1800, .25), eq: dsp.NewEqualizer(), code: newCoder(caller)}
	for i := range r.sync {
		r.sync[i] = r.code.training(i)
	}
	return r
}

// Correlate with the role-specific start of TRN. This fixes timing,
// absolute phase and gain independently of the duration of S.
func (r *receiver) acquire(age float64) {
	var xy complex128
	var yy float64
	for i := range syncLen {
		y := r.filter.At(age + float64(i)*r.filter.Period)
		xy += y * cmplx.Conj(r.sync[syncLen-1-i])
		yy += burst.Power(y)
	}
	score := burst.Power(xy) / (40 * syncLen * max(yy, 1e5))
	if score > .73 && score > r.best {
		r.best = score
		r.gain = xy / (40 * syncLen)
		r.filter.Wait = r.filter.Period - age
		r.filter.Prev = r.filter.At(age)
	}
}

func (r *receiver) push(x int16, put func(byte)) uint16 {
	f := &r.filter
	f.Push(x)
	if r.index == 0 {
		if f.Power > 1e4 && (r.best == 0 || f.Wait > f.Period/2) {
			r.acquire(0)
			if r.best > 0 {
				for j := 1; j < 8; j++ {
					r.acquire(float64(j) / 8)
				}
			}
		}
		if r.best == 0 || f.Wait > 0 {
			return 0
		}
		r.index = syncLen
	}
	if f.Wait > 0 {
		return 0
	}
	mid := f.At(f.Period/2 - f.Wait)
	z := r.eq.Filter(mid/r.gain, f.Symbol()/r.gain)
	i := r.index - 2
	r.index++
	if i < syncLen {
		return 0
	}
	r.symbol = z
	var target complex128
	var word uint16
	mu := .05
	switch {
	case i < 1280:
		target = r.code.training(i)
		mu = .25
	case r.width == 0:
		// TRN may be extended. The self-synchronizing descrambler
		// recovers within 23 bits once differential coding starts.
		var q int
		target, q = r.code.decide(z)
		r.window = r.window>>2 | uint32(q)<<30
		w := uint16(r.window >> 16)
		if w&0x888f == rateSync && uint16(r.window) == w {
			word = w
		} else if w&0x888f == rateSync|end && uint16(r.window)&0x888f == rateSync {
			word = w
		}
	default:
		var q int
		if r.width > 2 {
			target, q = r.decoder.Decode(z, r.width, r.data)
			if q >= 0 {
				q = r.code.clock(q, r.width, true)
			}
		} else {
			target, q = r.code.decide(z)
		}
		if put != nil && q >= 0 && r.data >= 128+r.delay() {
			for j := range r.width {
				put(byte(q>>j) & 1)
			}
		}
		r.data++
	}
	errPower := burst.Power(z - target)
	r.noise += .01 * (errPower - r.noise)
	// Average the known TRN symbols after convergence, before switching
	// to decisions that can underestimate noise on a marginal line.
	if i >= 512 && i < 1280 {
		r.trainingError += errPower / 768
	}
	if burst.Power(z) > .25 {
		r.eq.Adapt(target-z, mu)
		err := imag(z*cmplx.Conj(target)) / 40
		r.frequency = math.Max(-.04, min(.04, r.frequency+.001*err))
		r.gain *= cmplx.Rect(1, r.frequency+.08*err)
	} else {
		r.gain *= cmplx.Rect(1, r.frequency)
	}
	return word
}

// limitRates leaves a margin for the local echo present during duplex
// data. These are receiver thresholds in dB, not wire protocol values.
func (r *receiver) limitRates(rates uint16) uint16 {
	snr := 10 * math.Log10(40/max(r.trainingError, 1e-10))
	for width, minimum := range [...]float64{3: 16, 4: 19, 5: 22, 6: 25} {
		if snr < minimum {
			rates &^= rateBits[width]
		}
	}
	return rates
}

func (r *receiver) delay() int {
	if r.width > 2 {
		return burst.Traceback
	}
	return 0
}

func (r *receiver) startData(width int) {
	r.width = width
	r.decoder = burst.NewViterbi(burst.Trellis{Diff: gray[r.code.phase]})
}
