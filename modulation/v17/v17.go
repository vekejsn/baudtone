// Package v17 implements the half-duplex V.17 fax modem: trellis-coded
// QAM at 2400 baud, an 1800 Hz carrier and signed mono 8 kHz samples.
package v17

import (
	"math"
	"math/cmplx"

	"baudtone/dsp"
	"baudtone/internal/burst"
)

const (
	alternating = 256
	cdba        = 2976
	bridge      = 64
	shortCDBA   = 38
	ones        = 48
	syncLen     = 32
	traceback   = 16
)

// For each combination of uncoded bits, the two base points and their
// quarter turns give the eight subsets of the V.17 signal space.
var bases = [4][][2]complex128{
	{{6 - 6i, -2 + 6i}, {-2 + 2i, 6 - 2i}},
	{{-8 + 2i, -6 - 4i}, {2i, -6 + 4i}, {-6i, 2 - 4i}, {8 + 2i, 2 + 4i}},
	{{7 + 1i, -5 - 1i}, {3 - 3i, -1 + 3i}, {7 - 7i, -5 + 7i}, {-1 - 7i, 3 + 7i},
		{3 + 5i, -1 - 5i}, {-1 + 1i, 3 - 1i}, {-5 + 5i, 7 - 5i}, {-5 - 3i, 7 + 3i}},
	{{-8 - 3i, 9 + 2i}, {-8 + 1i, 9 - 2i}, {-4 - 3i, 5 + 2i}, {-4 + 1i, 5 - 2i},
		{4 - 3i, -3 + 2i}, {4 + 1i, -3 - 2i}, {-3i, 1 + 2i}, {1i, 1 - 2i},
		{8 - 3i, -7 + 2i}, {8 + 1i, -7 - 2i}, {-4 - 7i, 5 + 6i}, {-4 + 5i, 5 - 6i},
		{4 - 7i, -3 + 6i}, {4 + 5i, -3 - 6i}, {-7i, 1 + 6i}, {5i, 1 - 6i}},
}

var (
	points    [4][128]complex128
	nextState = [8][4]int{
		{0, 2, 3, 1}, {4, 7, 5, 6}, {1, 3, 2, 0}, {7, 4, 6, 5},
		{2, 0, 1, 3}, {6, 5, 7, 4}, {3, 1, 0, 2}, {5, 6, 4, 7},
	}
	pattern [cdba + bridge]complex128
)

type coder struct {
	reg               uint32
	diff, state, bits int
}

func (c *coder) clock(b byte, rx bool) byte {
	v := (b ^ byte(c.reg>>17) ^ byte(c.reg>>22)) & 1
	if !rx {
		b = v
	}
	c.reg = c.reg<<1 | uint32(b)
	return v
}

func (c *coder) encode(get func() byte) complex128 {
	q := 0
	for k := range c.bits {
		b := byte(1)
		if get != nil {
			b = get()
		}
		q |= int(c.clock(b, false)) << k
	}
	c.diff = (c.diff + q) & 3
	c.state = nextState[c.state][c.diff]
	return points[c.bits-3][q<<1&0x78|c.diff<<1|c.state>>2]
}

type training struct {
	length int
	seed   coder
	test   [ones]complex128
}

var sequences [4][2]training

func init() {
	for mode, pairs := range bases {
		for i, p := range pairs {
			a, b := p[0], p[1]
			for j, z := range [...]complex128{a, b, -1i * b, -1i * a, -a, -b, 1i * b, 1i * a} {
				points[mode][8*i+j] = z
			}
		}
	}
	// Generate the common scrambled training pattern, saving the states
	// at the two possible jumps to the final all-ones segment.
	c := coder{reg: 0x2ecdd5}
	phase := 0
	for i := range pattern {
		if i < cdba {
			d := c.clock(1, false)<<1 | c.clock(1, false)
			phase = [4]int{2, 3, 1, 0}[d]
		} else {
			w := uint16(0x8880) >> (2 * (i % 8))
			d := c.clock(byte(w), false)<<1 | c.clock(byte(w>>1), false)
			phase = (phase + [4]int{1, 0, 2, 3}[d]) & 3
		}
		pattern[i] = [4]complex128{-6 - 2i, 2 - 6i, 6 + 2i, -2 + 6i}[phase]
		if i+1 == shortCDBA || i+1 == len(pattern) {
			short := 0
			if i+1 == shortCDBA {
				short = 1
			}
			for m := range sequences {
				t := &sequences[m][short]
				t.length = i + 1
				t.seed = coder{reg: c.reg, bits: m + 3, diff: 1 - short}
				for j := range t.test {
					t.test[j] = t.seed.encode(nil)
				}
			}
		}
	}
}

func sequence(rate int, short bool) *training {
	if rate < 7200 || rate > 14400 || rate%2400 != 0 {
		panic("v17: invalid bit rate")
	}
	i := 0
	if short {
		i = 1
	}
	return &sequences[rate/2400-3][i]
}

type Transmitter struct {
	tx       burst.Modulator
	training *training
	code     coder
	index    int
}

// NewTransmitter starts a 7200, 9600, 12000 or 14400 bps burst. T.30
// uses long training for the training check and short training for pages.
func NewTransmitter(rate int, short bool) Transmitter {
	t := sequence(rate, short)
	return Transmitter{tx: burst.NewModulator(2400, 1800, .25), training: t, code: t.seed, index: -alternating}
}

// Next requests one bit at a time after training. Provide 32 extra symbols
// of ones after the payload to drain the filters and receiver traceback.
func (t *Transmitter) Next(get func() byte) int16 {
	if t.tx.Ready() {
		i := t.index
		t.index++
		var z complex128
		switch {
		case i < 0:
			z = [2]complex128{-6 - 2i, 2 - 6i}[i&1]
		case i < t.training.length:
			z = pattern[i]
		case i < t.training.length+ones:
			z = t.training.test[i-t.training.length]
		default:
			z = t.code.encode(get)
		}
		t.tx.Symbol(z)
	}
	return t.tx.Next(820)
}

type Receiver struct {
	rx              burst.Matched
	training        *training
	code            coder
	index           int
	gain            complex128
	frequency, best float64
	eq              dsp.Equalizer
	path            [traceback + 1][8]uint16
	metric          [8]float64
}

// NewReceiver searches for the selected training pattern in a new burst.
func NewReceiver(rate int, short bool) Receiver {
	t := sequence(rate, short)
	r := Receiver{training: t, code: t.seed, rx: burst.NewMatched(2400, 1800, .25), eq: dsp.NewEqualizer()}
	for i := range r.metric {
		r.metric[i] = math.Inf(1)
	}
	r.metric[t.seed.state] = 0
	return r
}

func (r *Receiver) acquire(age float64) {
	var xy complex128
	var yy float64
	for i := range syncLen {
		y := r.rx.At(age + float64(i)*r.rx.Period)
		xy += y * cmplx.Conj(pattern[syncLen-1-i])
		yy += burst.Power(y)
	}
	score := burst.Power(xy) / (40 * syncLen * max(yy, 1e5))
	if score > .8 && score > r.best {
		r.best = score
		r.gain = xy / (40 * syncLen)
		r.rx.Wait = r.rx.Period - age
		r.rx.Prev = r.rx.At(age)
	}
}

// Push accepts one sample. Output is delayed by the Viterbi traceback.
func (r *Receiver) Push(x int16, put func(byte)) {
	r.rx.Push(x)
	if r.index == 0 {
		if r.rx.Power > 1e4 && (r.best == 0 || r.rx.Wait > r.rx.Period/2) {
			r.acquire(0)
			if r.best > 0 {
				for j := 1; j < 8; j++ {
					r.acquire(float64(j) / 8)
				}
			}
		}
		if r.best == 0 || r.rx.Wait > 0 {
			return
		}
		r.index = syncLen
	}
	if r.rx.Wait > 0 {
		return
	}
	mid := r.rx.At(r.rx.Period/2 - r.rx.Wait)
	y := r.rx.Symbol()
	z := r.eq.Filter(mid/r.gain, y/r.gain)
	i := r.index - 2
	r.index++
	if i < syncLen {
		return
	}
	var target complex128
	mu := .25
	switch {
	case i < r.training.length:
		target = pattern[i]
	case i < r.training.length+ones:
		target = r.training.test[i-r.training.length]
	default:
		target = r.decode(z, i-r.training.length-ones, put)
		mu = .05
	}
	if burst.Power(z) < .25 {
		r.gain *= cmplx.Rect(1, r.frequency)
		return
	}
	r.eq.Adapt(target-z, mu)
	err := imag(z*cmplx.Conj(target)) / 40
	r.frequency = min(.04, max(-.04, r.frequency+.001*err))
	r.gain *= cmplx.Rect(1+.005*real((z-target)*cmplx.Conj(target))/40, r.frequency+.08*err)
}

// The low three label bits select a trellis branch. Minimize over the
// uncoded bits once per subset, then update the eight survivor paths.
func (r *Receiver) decode(z complex128, n int, put func(byte)) complex128 {
	const depth = traceback + 1
	var dist, metric [8]float64
	var label [8]int
	for i := range dist {
		dist[i], metric[i] = math.Inf(1), math.Inf(1)
	}
	p := points[r.code.bits-3][:2<<r.code.bits]
	for j, v := range p {
		if d := burst.Power(v - z); d < dist[j&7] {
			dist[j&7], label[j&7] = d, j
		}
	}
	h := &r.path[n%depth]
	best := 0
	for from, m := range r.metric {
		for d, to := range nextState[from] {
			subset := 2*d | to>>2
			if cost := m + dist[subset]; cost < metric[to] {
				metric[to] = cost
				h[to] = uint16(from<<8 | label[subset])
				if cost < metric[best] {
					best = to
				}
			}
		}
	}
	for i, m := range metric {
		r.metric[i] = m - metric[best]
	}
	target := p[byte(h[best])]
	if n >= traceback {
		for j := range traceback {
			best = int(r.path[(n-j)%depth][best] >> 8)
		}
		v := int(byte(r.path[(n-traceback)%depth][best])) >> 1
		q := v&^3 | (v-r.code.diff)&3
		r.code.diff = v & 3
		for k := range r.code.bits {
			put(r.code.clock(byte(q>>k)&1, true))
		}
	}
	return target
}
