// Package v27ter implements the long-training, half-duplex V.27ter modem
// used by Group 3 fax. Both rates use signed 8 kHz mono samples.
package v27ter

import (
	"math"
	"math/cmplx"

	"baudtone/internal/burst"
)

const (
	reversals = 50
	training  = 1074
	testOnes  = 8
)

var (
	change        = [2][8]int{{0, 2, 6, 4}, {1, 0, 2, 3, 6, 7, 5, 4}}
	phasor        [8]complex128
	trainingSigns [training]int
	dataSeed      scrambler
)

func init() {
	for i := range phasor {
		phasor[i] = cmplx.Rect(1, float64(i)*math.Pi/4)
	}
	// Segment 4 uses the first bit of each scrambled triplet even at
	// 2400 bps. Segment 5 continues with the same scrambler state.
	dataSeed.reg = 0x3c
	for i := range trainingSigns {
		trainingSigns[i] = int(dataSeed.clock(1, false))
		dataSeed.clock(1, false)
		dataSeed.clock(1, false)
	}
}

type scrambler struct {
	reg   uint16
	count int
}

func (s *scrambler) clock(bit byte, receive bool) byte {
	x := uint16(bit) ^ ((s.reg>>5 ^ s.reg>>6) & 1)
	if s.count == 33 {
		x ^= 1
	}
	wire := x
	if receive {
		wire = uint16(bit)
	}
	if s.count == 33 || ((s.reg>>7^wire)&(s.reg>>8^wire)&(s.reg>>11^wire)&1) != 0 {
		s.count = 0
	} else {
		s.count++
	}
	s.reg = s.reg<<1 | wire
	return byte(x)
}

func params(rate int) (bits, baud int) {
	switch rate {
	case 2400:
		return 2, 1200
	case 4800:
		return 3, 1600
	}
	panic("v27ter: rate must be 2400 or 4800")
}

type Transmitter struct {
	bits, index, state int
	s                  scrambler
	tx                 burst.Modulator
}

// NewTransmitter starts a new burst at 2400 or 4800 bps.
func NewTransmitter(rate int) Transmitter {
	bits, baud := params(rate)
	return Transmitter{s: dataSeed, bits: bits, tx: burst.NewModulator(baud, 1800, .5)}
}

// Next returns one sample. Supply one bit per callback, followed by at
// least 32 symbols of ones to drain the pulse shaping filter.
func (t *Transmitter) Next(bit func() byte) int16 {
	if t.tx.Ready() {
		delta := 4
		switch {
		case t.index < reversals:
		case t.index < reversals+training:
			delta = 4 * trainingSigns[t.index-reversals]
		default:
			word := 0
			for range t.bits {
				b := byte(1)
				if t.index >= reversals+training+testOnes {
					b = bit()
				}
				word = word<<1 | int(t.s.clock(b, false))
			}
			delta = change[t.bits-2][word]
		}
		t.index++
		t.state = (t.state + delta) & 7
		t.tx.Symbol(phasor[t.state])
	}
	return t.tx.Next(5200)
}

const syncSymbols = 64

type Receiver struct {
	bits, index int
	best        float64
	rx          burst.LongMatched
	s           scrambler
}

// NewReceiver searches for the scrambled reversals at 2400 or 4800 bps.
func NewReceiver(rate int) Receiver {
	bits, baud := params(rate)
	return Receiver{bits: bits, rx: burst.NewLongMatched(baud, 1800, .5), s: dataSeed}
}

func dot(a, b complex128) float64 {
	return real(a)*real(b) + imag(a)*imag(b)
}

// Correlate differential symbols so that the initial carrier phase and
// a small frequency offset do not affect training acquisition.
func (r *Receiver) acquire() {
	v := r.rx.At(0)
	var sum, energy float64
	for i := 0; i < syncSymbols; i++ {
		u := r.rx.At(float64(i+1) * r.rx.Period)
		sum += float64(1-2*trainingSigns[syncSymbols-1-i]) * dot(v, u)
		energy += dot(v, v) + dot(u, u)
		v = u
	}
	if energy < 1e6 || sum*2 < 0.88*energy {
		return
	}
	if q := sum * 2 / energy; q > r.best {
		r.best, r.rx.Wait, r.rx.Prev = q, r.rx.Period, r.rx.At(0)
	}
}

// Push consumes one sample and emits recovered bits in transmission order
// after the long training sequence. Reset with NewReceiver between bursts.
func (r *Receiver) Push(x int16, put func(byte)) {
	r.rx.Push(x)
	if r.index == 0 {
		if r.rx.Power > 1e4 && (r.best == 0 || r.rx.Wait > r.rx.Period/2) {
			r.acquire()
		}
		if r.best == 0 || r.rx.Wait > 0 {
			return
		}
		r.index = syncSymbols
	}
	if r.rx.Wait > 0 {
		return
	}
	prev := r.rx.Prev
	_, y := r.rx.Symbol()
	d := y * cmplx.Conj(prev)
	r.index++
	if r.index <= training {
		return
	}
	best, score := 0, math.Inf(-1)
	for word, p := range change[r.bits-2][:1<<r.bits] {
		if q := dot(d, phasor[p]); q > score {
			score, best = q, word
		}
	}
	for i := r.bits - 1; i >= 0; i-- {
		b := r.s.clock(byte(best>>i)&1, true)
		if r.index > training+testOnes {
			put(b)
		}
	}
}
