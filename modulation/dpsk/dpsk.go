// Package dpsk implements the 600-baud differential four-phase signal used
// by V.22 and Bell 212A. Dibits are stored first bit in the high position.
package dpsk

import (
	"math"
	"sync"

	"baudtone/dsp"
	"baudtone/modulation/qam"
)

const (
	Baud    = 600
	BitRate = 2 * Baud
	span    = 8 // symbols, including both sides of the pulse
	rolloff = 0.75
)

// Scrambler implements the self-synchronizing 1 + x^-14 + x^-17
// telecommunications randomizer. The run counter observes the wire bits.
type Scrambler struct {
	history uint32
	ones    int
}

func (s *Scrambler) bit(b byte, receive bool) byte {
	v := b ^ byte((s.history>>13^s.history>>16)&1)
	if s.ones == 64 {
		v ^= 1
		s.ones = 0
	}
	wire := v
	if receive {
		wire = b
	}
	s.history = (s.history << 1) | uint32(wire)
	if wire == 1 {
		s.ones++
	} else {
		s.ones = 0
	}
	return v
}

func (s *Scrambler) Encode(b byte) byte { return s.bit(b, false) }
func (s *Scrambler) Decode(b byte) byte { return s.bit(b, true) }

// V.22 Table 1: 00 +90, 01 unchanged, 10 +180, 11 -90 degrees.
var rotation = [4]complex128{1i, 1, -1, -1i}

type Transmitter struct {
	symbols             [span]complex128
	pulse               *[256][span]float64
	carrier, step, peak float64
	rate, clock         int
	phase               complex128
	scrambler           Scrambler
	s1                  byte
}

// Pulse phases are expressed in symbol intervals, independent of PCM rate.
var transmitPulse = sync.OnceValue(func() *[256][span]float64 {
	var pulse [256][span]float64
	for p := range pulse {
		for i := range pulse[p] {
			pulse[p][i] = dsp.RootRaisedCosine(float64(i-span/2)+float64(p)/256, rolloff)
		}
	}
	return &pulse
})

func NewTransmitter(rate, hz int, db float64) *Transmitter {
	return &Transmitter{rate: rate, clock: rate, step: 2 * math.Pi * float64(hz) / float64(rate),
		peak: dsp.Peak(db), phase: 1, pulse: transmitPulse()}
}

// Next emits one real passband sample. During U1 the wire dibit is always 11.
func (t *Transmitter) Next(u1 bool, nextBit func() byte) int16 {
	mode := Data
	if u1 {
		mode = U1
	}
	return t.NextMode(mode, nextBit)
}

type Mode uint8

const (
	Data Mode = iota
	U1        // unscrambled ones
	S1        // alternating unscrambled 00,11
	QAM       // 2400 bps, four bits per symbol
)

// NextMode changes encoding at a symbol boundary without disturbing the
// carrier, pulse shaper, differential state or scrambler.
func (t *Transmitter) NextMode(mode Mode, nextBit func() byte) int16 {
	if t.clock >= t.rate {
		t.clock -= t.rate
		d := byte(3)
		switch mode {
		case S1:
			d = t.s1
			t.s1 ^= 3
		case Data, QAM:
			d = t.scrambler.Encode(nextBit()) << 1
			d |= t.scrambler.Encode(nextBit())
		}
		t.phase *= rotation[d]
		copy(t.symbols[1:], t.symbols[:span-1])
		t.symbols[0] = t.phase
		if mode == QAM {
			pair := t.scrambler.Encode(nextBit()) << 1
			pair |= t.scrambler.Encode(nextBit())
			t.symbols[0] *= qam.Point(pair)
		}
	}
	h := &t.pulse[t.clock*256/t.rate]
	t.clock += Baud
	var z complex128
	for i, x := range t.symbols {
		z += x * complex(h[i], 0)
	}
	s, c := math.Sincos(t.carrier)
	t.carrier += t.step
	if t.carrier >= 2*math.Pi {
		t.carrier -= 2 * math.Pi
	}
	return dsp.Clip(t.peak * (real(z)*c - imag(z)*s))
}

// Samples returns the last midpoint and symbol-center matched-filter outputs.
func (r *Receiver) Samples() (complex128, complex128) { return r.mid, r.prev }

type Receiver struct {
	step, carrier, interval, until, gain float64
	history                              []complex128
	pos                                  int
	taps                                 *[32][]float64
	half                                 bool
	prev, mid                            complex128
	avg                                  float64
	descrambler                          Scrambler
	Power, TimingError                   float64
	// SymbolPower is instantaneous, unlike the smoothed carrier estimate.
	SymbolPower float64
	// Wire is the latest differential decision before descrambling.
	Wire byte
}

// Share the read-only filter bank for telephone audio. Other PCM rates
// get a private bank so arbitrary rates don't grow a permanent cache.
var taps8k = sync.OnceValue(func() *[32][]float64 { return receiveTaps(8000) })

func receiveTaps(rate int) *[32][]float64 {
	period := float64(rate) / Baud
	n := int(math.Ceil(span*period)) + 1
	var taps [32][]float64
	bank := make([]float64, len(taps)*n)
	// Matched filter at fractional sample delays. Only evaluate the filter
	// twice a symbol, rather than at the (potentially very high) PCM rate.
	for j := range taps {
		taps[j] = bank[j*n : (j+1)*n]
		for i := range taps[j] {
			t := (float64(i)-float64(j)/32)/period - span/2
			taps[j][i] = 2 * dsp.RootRaisedCosine(t, rolloff) / period
		}
	}
	return &taps
}

func NewReceiver(rate, hz int, gain float64) *Receiver {
	var taps *[32][]float64
	if rate == 8000 {
		taps = taps8k()
	} else {
		taps = receiveTaps(rate)
	}
	return &Receiver{step: 2 * math.Pi * float64(hz) / float64(rate), interval: float64(rate) / Baud / 2,
		gain: gain, taps: taps, history: make([]complex128, len(taps[0]))}
}

func norm(z complex128) float64    { return real(z)*real(z) + imag(z)*imag(z) }
func conj(z complex128) complex128 { return complex(real(z), -imag(z)) }

// Push returns a descrambled dibit when ready. Comparing adjacent symbols
// cancels arbitrary initial carrier phase and small carrier offsets.
func (r *Receiver) Push(sample int16) (byte, bool) {
	s, c := math.Sincos(r.carrier)
	r.carrier += r.step
	if r.carrier >= 2*math.Pi {
		r.carrier -= 2 * math.Pi
	}
	r.pos--
	if r.pos < 0 {
		r.pos = len(r.history) - 1
	}
	x := float64(sample)
	r.history[r.pos] = complex(x*c, -x*s)
	r.until--
	if r.until > 0 {
		return 0, false
	}
	h := r.taps[min(31, int(-r.until*32))]
	r.until += r.interval
	var z complex128
	j := r.pos
	for _, tap := range h {
		z += complex(tap, 0) * r.history[j]
		j++
		if j == len(r.history) {
			j = 0
		}
	}
	r.half = !r.half
	if r.half {
		r.mid = z
		return 0, false
	}

	// Gardner timing error: a midpoint closer to the previous symbol
	// means the sampler is early. Normalize for receive level.
	r.SymbolPower = norm(z) / 2
	r.avg += 0.1 * (2*r.SymbolPower - r.avg)
	r.Power = r.avg / 2
	err := real((r.prev-z)*conj(r.mid)) / max(1, r.avg)
	r.TimingError = max(-1, min(1, err))
	r.until += r.interval * r.gain * 0.4 * r.TimingError
	diff := z * conj(r.prev)
	r.prev = z
	switch {
	case real(diff) > math.Abs(imag(diff)):
		r.Wire = 1
	case -real(diff) > math.Abs(imag(diff)):
		r.Wire = 2
	case imag(diff) > 0:
		r.Wire = 0
	default:
		r.Wire = 3
	}
	d := r.descrambler.Decode(r.Wire>>1) << 1
	d |= r.descrambler.Decode(r.Wire & 1)
	return d, true
}
